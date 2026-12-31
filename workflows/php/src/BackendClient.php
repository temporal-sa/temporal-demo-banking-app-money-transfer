<?php

declare(strict_types=1);

namespace Banking;

use Psr\Log\LoggerInterface;
use Symfony\Contracts\HttpClient\Exception\TransportExceptionInterface;

/**
 * Pushes step updates, approvals and Bug in Workflow Worker reports to the
 * API, and asks it which Bug in Workflow queues to run. Every push is best
 * effort: a missed UI update shouldn't fail the Activity. With no URL, calls
 * do nothing.
 */
final class BackendClient implements BugControlInterface
{
    /**
     * Bounds one call to the API, in seconds, connection and body included. An
     * Activity makes up to two callbacks around about a second of work, so
     * this keeps a slow API well inside the Activities' 5 s StartToClose
     * timeout. Timing out there would retry the Activity and replay its UI
     * events.
     */
    public const CALLBACK_TIMEOUT = 1.0;

    private readonly string $baseUrl;
    private readonly HttpClient $http;

    public function __construct(string $baseUrl, private readonly LoggerInterface $logger = new StderrLogger())
    {
        $this->baseUrl = \rtrim($baseUrl, '/');
        $this->http = new HttpClient($this->baseUrl, self::CALLBACK_TIMEOUT);
    }

    /** Sends a step update for the browser. */
    public function emit(
        string $workflowId,
        string $step,
        string $status,
        int $attempt = 1,
        int $maxAttempts = 1,
        ?string $error = null,
        string $detail = '',
    ): void {
        $event = [
            'workflow_id' => $workflowId,
            'step' => $step,
            'status' => $status,
            'attempt' => $attempt,
            'max_attempts' => $maxAttempts,
            'detail' => $detail,
            'timestamp' => \date(DATE_ATOM),
        ];
        if ($error !== null && $error !== '') {
            $event['error'] = $error;
        }
        $this->send('POST', '/api/internal/events', $event);
    }

    /** Adds a pending approval. */
    public function registerApproval(string $workflowId, array $input): void
    {
        $this->send('POST', "/api/internal/pending-approvals/{$workflowId}", [
            'from_account' => $input['fromAccount'],
            'to_account' => $input['toAccount'],
            'amount' => $input['amount'],
            'created_at' => \date(DATE_ATOM),
        ]);
    }

    /** Drops a pending approval. */
    public function removeApproval(string $workflowId): void
    {
        $this->send('DELETE', "/api/internal/pending-approvals/{$workflowId}");
    }

    public function bugQueues(): array
    {
        if ($this->baseUrl === '') {
            return [];
        }
        $path = '/api/internal/bug-queues';
        [$status, $data] = $this->http->request('GET', $path);
        if ($status !== 200) {
            throw new \RuntimeException("GET {$path}: {$status}");
        }
        $queues = \json_decode($data, true, flags: JSON_THROW_ON_ERROR);
        if (!\is_array($queues)) {
            throw new \RuntimeException("GET {$path}: not a list");
        }
        return \array_map(
            static fn(array $q): BugQueue => new BugQueue((string) $q['task_queue'], (string) $q['version']),
            $queues,
        );
    }

    public function reportWorker(string $taskQueue, string $identity, string $version, string $state): void
    {
        $this->send('POST', '/api/internal/bug-workers', [
            'task_queue' => $taskQueue,
            'identity' => $identity,
            'version' => $version,
            'state' => $state,
        ]);
    }

    private function send(string $method, string $path, ?array $body = null): void
    {
        if ($this->baseUrl === '') {
            return;
        }
        try {
            [$status] = $this->http->request($method, $path, $body);
        } catch (TransportExceptionInterface $e) {
            $this->logger->warning("API callback failed: method={$method} path={$path} error={$e->getMessage()}");
            return;
        }
        if ($status < 200 || $status > 299) {
            $this->logger->warning("API callback was rejected: method={$method} path={$path} status={$status}");
        }
    }
}
