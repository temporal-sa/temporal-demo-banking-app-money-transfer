package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// BankError is the bank refusing a call. A 5xx, such as an outage, is worth
// retrying; a 4xx, such as an invalid account, will fail again.
type BankError struct {
	Status  int
	Message string
}

func (e *BankError) Error() string { return e.Message }

// Retryable says whether the same call may work later: an outage, a timeout
// or a rate limit.
func (e *BankError) Retryable() bool {
	return e.Status >= 500 || e.Status == http.StatusRequestTimeout || e.Status == http.StatusTooManyRequests
}

// BankClient calls the bank's withdraw and deposit API. In this demo, the
// app's server plays the bank.
type BankClient struct {
	baseURL string
	http    *http.Client
}

// bankTimeout bounds one call to the bank. The fake bank takes about two seconds.
// With a callback to the API before and after it (up to callbackTimeout
// each), a hung bank still fails the Activity inside its 5 s StartToClose
// timeout, so the Activity reports the failure itself.
const bankTimeout = 2500 * time.Millisecond

// NewBankClient returns a client for the bank at baseURL. With no URL, every
// call fails as an outage.
func NewBankClient(baseURL string) *BankClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = maxConnectionsPerHost
	transport.MaxIdleConnsPerHost = maxConnectionsPerHost
	return &BankClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: bankTimeout, Transport: transport},
	}
}

// Withdraw takes the amount out of the request's account and returns the
// bank's confirmation ID.
func (b *BankClient) Withdraw(ctx context.Context, transferID string, request BankRequest, attempt int) (string, error) {
	return b.call(ctx, "withdraw", transferID, map[string]any{
		"account": request.Account, "amount": request.Amount,
		"idempotency_key": request.IdempotencyKey, "attempt": attempt,
	})
}

// Deposit puts the amount in the request's account and returns the bank's
// confirmation ID.
func (b *BankClient) Deposit(ctx context.Context, transferID string, request BankRequest, attempt int) (string, error) {
	return b.call(ctx, "deposit", transferID, map[string]any{
		"account": request.Account, "amount": request.Amount,
		"idempotency_key": request.IdempotencyKey, "attempt": attempt,
	})
}

// UndoWithdraw reverses the withdrawal with this confirmation ID and returns
// the bank's confirmation ID for the reversal.
func (b *BankClient) UndoWithdraw(ctx context.Context, transferID, withdrawalID string, attempt int) (string, error) {
	// The withdrawal's ID is the key: undoing the same withdrawal twice is one reversal.
	return b.call(ctx, "undo-withdraw", transferID, map[string]any{
		"withdrawal_id": withdrawalID, "idempotency_key": withdrawalID, "attempt": attempt,
	})
}

func (b *BankClient) call(ctx context.Context, operation, transferID string, body map[string]any) (string, error) {
	if b.baseURL == "" {
		return "", &BankError{Status: http.StatusServiceUnavailable, Message: "BANKING_BACKEND_URL isn't set, so the bank can't be reached"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("encode the %s request: %w", operation, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		b.baseURL+"/api/internal/bank/"+operation+"/"+transferID, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("build the %s request: %w", operation, err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := b.http.Do(request)
	if err != nil {
		return "", &BankError{Status: http.StatusServiceUnavailable, Message: "The bank can't be reached: " + err.Error()}
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))

	// The reply's JSON, or nothing if it isn't JSON, such as a proxy's error page.
	var reply struct {
		Detail         string `json:"detail"`
		ConfirmationID string `json:"confirmation_id"`
	}
	_ = json.Unmarshal(data, &reply)
	if response.StatusCode >= 400 {
		message := reply.Detail
		if message == "" {
			message = "The bank refused the " + operation
		}
		return "", &BankError{Status: response.StatusCode, Message: message}
	}
	if reply.ConfirmationID == "" {
		// Without the ID, a later undo couldn't name the withdrawal.
		return "", &BankError{Status: http.StatusBadGateway, Message: "The bank's reply had no confirmation ID"}
	}
	return reply.ConfirmationID, nil
}
