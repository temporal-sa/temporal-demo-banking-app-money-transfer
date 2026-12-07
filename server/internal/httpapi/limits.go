package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// clientIP is the address a request is rate-limited by.
//
// On tmprl-demo.cloud, TLS ends at an AWS NLB that passes the client address
// to Traefik by proxy protocol; Traefik trusts forwarded headers only from
// peers inside the cluster VPC, so it deletes any X-Forwarded-For an internet
// client sends and sets it to the address that connected to it. The app's TCP
// peer is then Traefik (or the platform's presence proxy, which copies the
// header unchanged), so the client is the rightmost X-Forwarded-For entry:
// the hop the last trusted proxy added. Entries to its left are whatever
// earlier, untrusted parties wrote and are never used. Without a trusted peer
// (locally, or BANKING_TRUSTED_PROXIES unset) the header is ignored and the
// TCP peer is the client.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if !isTrusted(peer, trusted) {
		return peer.String()
	}
	values := r.Header.Values("X-Forwarded-For")
	if len(values) == 0 {
		return peer.String()
	}
	hops := strings.Split(values[len(values)-1], ",")
	if last, err := netip.ParseAddr(strings.TrimSpace(hops[len(hops)-1])); err == nil {
		return last.Unmap().String()
	}
	return peer.String()
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ipLimiter is a token bucket per client IP.
type ipLimiter struct {
	limit rate.Limit
	burst int

	mu        sync.Mutex
	buckets   map[string]*rate.Limiter
	lastSweep time.Time
}

func newIPLimiter(perSecond float64, burst int) *ipLimiter {
	return &ipLimiter{limit: rate.Limit(perSecond), burst: burst, buckets: map[string]*rate.Limiter{}}
}

// allow takes a token from ip's bucket, or reports how long until one is
// free.
func (l *ipLimiter) allow(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(now)
	b, ok := l.buckets[ip]
	if !ok {
		b = rate.NewLimiter(l.limit, l.burst)
		l.buckets[ip] = b
	}
	res := b.ReserveN(now, 1)
	if delay := res.DelayFrom(now); delay > 0 {
		res.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// sweepLocked forgets, once a minute, the buckets that have refilled: they
// behave exactly like new ones, so memory only holds recently active IPs.
func (l *ipLimiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for ip, b := range l.buckets {
		if b.TokensAt(now) >= float64(l.burst) {
			delete(l.buckets, ip)
		}
	}
}

// rateLimit refuses a client IP's requests beyond the limiter's rate with a
// 429 and a Retry-After in whole seconds.
func (s *Server) rateLimit(l *ipLimiter, detail string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r, s.Config.Limits.TrustedProxies)
		if ok, wait := l.allow(ip, time.Now()); !ok {
			s.log().Debug("rate limited", "client_ip", ip, "method", r.Method, "path", r.URL.Path)
			tooMany(w, http.StatusTooManyRequests, wait, detail)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// tooMany refuses a request for now, saying when to try again.
func tooMany(w http.ResponseWriter, status int, wait time.Duration, detail string) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeDetail(w, status, detail)
}

// openTransfers counts the transfers whose Workflows haven't finished, so a
// browser, and the server as a whole, can't keep starting more. It tracks
// Workflows rather than the sessions' records: forgetting transfers (a reset,
// a scenario change, an evicted session) doesn't stop their Workflows, so it
// doesn't free their places. A place is freed when an update ends the
// transfer, or once the Workflow's execution timeout has closed it.
type openTransfers struct {
	mu         sync.Mutex
	byWorkflow map[string]openTransfer
}

type openTransfer struct {
	session  string
	deadline time.Time
}

// capRefusal is why a start was refused: the status, the detail, and when a
// place should be free.
type capRefusal struct {
	status int
	detail string
	wait   time.Duration
}

// reserve takes a place for a new Workflow that closes by deadline, unless
// the session or the server is at its cap.
func (o *openTransfers) reserve(perSession, overall int, session, workflowID string, now, deadline time.Time) *capRefusal {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.byWorkflow == nil {
		o.byWorkflow = map[string]openTransfer{}
	}
	var mine int
	var nextMine, nextAny time.Time
	for id, t := range o.byWorkflow {
		if !now.Before(t.deadline) {
			delete(o.byWorkflow, id)
			continue
		}
		if nextAny.IsZero() || t.deadline.Before(nextAny) {
			nextAny = t.deadline
		}
		if t.session == session {
			mine++
			if nextMine.IsZero() || t.deadline.Before(nextMine) {
				nextMine = t.deadline
			}
		}
	}
	switch {
	case mine >= perSession:
		return &capRefusal{http.StatusTooManyRequests,
			fmt.Sprintf("You already have %d transfers in progress; wait for one to finish", perSession), nextMine.Sub(now)}
	case len(o.byWorkflow) >= overall:
		return &capRefusal{http.StatusServiceUnavailable,
			"The demo is busy with other people's transfers; try again shortly", nextAny.Sub(now)}
	}
	o.byWorkflow[workflowID] = openTransfer{session: session, deadline: deadline}
	return nil
}

// release frees a Workflow's place: it finished, or never started.
func (o *openTransfers) release(workflowID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.byWorkflow, workflowID)
}

// limitBody caps every request body at Limits.MaxBodyBytes: a declared length
// over the cap is refused at once, and any other body stops being read at the
// cap, which decodeBody turns into a 413.
func (s *Server) limitBody(next http.Handler) http.Handler {
	limit := s.Config.Limits.MaxBodyBytes
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			writeDetail(w, http.StatusRequestEntityTooLarge, "The request body is too large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

// decodeBody reads the request body as exactly one JSON value into v. A body
// over the size cap is a 413; anything else that isn't one well-formed value
// of v's shape is a 422 with the given detail. It reports whether v was
// filled.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, detail string) bool {
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(v)
	if err == nil {
		// A second value after the first isn't one JSON object.
		if _, next := dec.Token(); !errors.Is(next, io.EOF) {
			err = errors.Join(errors.New("trailing data after the JSON value"), next)
		}
	}
	if err == nil {
		return true
	}
	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		writeDetail(w, http.StatusRequestEntityTooLarge, "The request body is too large")
		return false
	}
	writeDetail(w, http.StatusUnprocessableEntity, detail)
	return false
}
