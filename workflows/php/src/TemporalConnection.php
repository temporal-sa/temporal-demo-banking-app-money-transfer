<?php

declare(strict_types=1);

namespace Banking;

use Temporal\Worker\ServiceCredentials;

/**
 * How the Worker connects to Temporal, from the same environment variables
 * as the other Workers:
 * - TEMPORAL_API_KEY: an API key, over TLS (Temporal Cloud);
 * - TEMPORAL_TLS_CLIENT_CERT_PATH and TEMPORAL_TLS_CLIENT_KEY_PATH: mTLS
 *   with a client certificate (Temporal Cloud);
 * - neither: no TLS (a local dev server).
 *
 * RoadRunner, not PHP, holds the connection. It reads TLS from its config,
 * so this gives the TLS settings as RoadRunner -o options. It reads the API
 * key from the PHP worker, so worker.php passes credentials() to the
 * WorkerFactory. The API key never goes on a command line or in a log.
 */
final class TemporalConnection
{
    /** @param array<string, string> $env */
    public function __construct(private readonly array $env) {}

    public static function fromEnvironment(): self
    {
        return new self(\getenv());
    }

    public function credentials(): ServiceCredentials
    {
        $credentials = ServiceCredentials::create();
        $apiKey = $this->get('TEMPORAL_API_KEY');
        return $apiKey === '' ? $credentials : $credentials->withApiKey($apiKey);
    }

    /**
     * The RoadRunner options that turn on TLS for the Temporal connection,
     * such as ['-o', 'temporal.tls.server_name=...']. Empty for a local
     * dev server.
     *
     * @return list<string>
     */
    public function roadRunnerOptions(): array
    {
        $cert = $this->get('TEMPORAL_TLS_CLIENT_CERT_PATH');
        $key = $this->get('TEMPORAL_TLS_CLIENT_KEY_PATH');
        if ($cert !== '' && $key !== '') {
            $settings = ['cert' => $cert, 'key' => $key];
        } elseif ($this->get('TEMPORAL_API_KEY') !== '') {
            // TLS with no client certificate. Without use_h2c, RoadRunner
            // would try to load a certificate and key from empty paths.
            $settings = ['use_h2c' => 'true'];
        } else {
            return [];
        }
        $settings['server_name'] = $this->host();

        $options = [];
        foreach ($settings as $name => $value) {
            $options[] = '-o';
            $options[] = "temporal.tls.{$name}={$value}";
        }
        return $options;
    }

    /** Which connection this is, for the startup log. */
    public function describe(): string
    {
        return match (true) {
            $this->get('TEMPORAL_TLS_CLIENT_CERT_PATH') !== '' && $this->get('TEMPORAL_TLS_CLIENT_KEY_PATH') !== '' => 'mTLS',
            $this->get('TEMPORAL_API_KEY') !== '' => 'API key over TLS',
            default => 'no TLS',
        };
    }

    /** The host part of TEMPORAL_ADDRESS, which TLS checks the server's certificate against. */
    private function host(): string
    {
        $address = $this->get('TEMPORAL_ADDRESS') ?: 'localhost:7233';
        $colon = \strrpos($address, ':');
        return $colon === false ? $address : \substr($address, 0, $colon);
    }

    private function get(string $name): string
    {
        return \trim((string) ($this->env[$name] ?? ''));
    }
}
