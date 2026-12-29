<?php

declare(strict_types=1);

namespace Banking;

use Symfony\Component\HttpClient\HttpClient as SymfonyHttpClient;
use Symfony\Contracts\HttpClient\Exception\TransportExceptionInterface;
use Symfony\Contracts\HttpClient\HttpClientInterface;

/**
 * JSON calls to one base URL, each bounded by a timeout that covers the
 * connection and the whole reply. One client keeps its connections open
 * between calls. A reply is read up to 1 MB, as the Go Worker does.
 */
final class HttpClient
{
    public const MAX_REPLY_BYTES = 1 << 20;

    private readonly HttpClientInterface $http;

    public function __construct(private readonly string $baseUrl, float $timeout)
    {
        $this->http = SymfonyHttpClient::create([
            'timeout' => $timeout,
            'max_duration' => $timeout,
            'headers' => ['Accept' => 'application/json'],
        ]);
    }

    /**
     * Sends the request and returns the reply's status and body, the body cut
     * at 1 MB.
     *
     * @return array{int, string}
     * @throws TransportExceptionInterface when the server can't be reached or doesn't answer in time
     */
    public function request(string $method, string $path, ?array $body = null): array
    {
        $options = $body === null ? [] : ['json' => $body];
        $response = $this->http->request($method, $this->baseUrl . $path, $options);
        $status = $response->getStatusCode();

        $data = '';
        foreach ($this->http->stream($response) as $chunk) {
            $data .= $chunk->getContent();
            if (\strlen($data) > self::MAX_REPLY_BYTES) {
                $response->cancel();
                $data = \substr($data, 0, self::MAX_REPLY_BYTES);
                break;
            }
        }
        return [$status, $data];
    }
}
