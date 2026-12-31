<?php

declare(strict_types=1);

namespace Banking\Tests;

use Banking\TemporalConnection;
use PHPUnit\Framework\TestCase;

/** The RoadRunner TLS settings and the API key, from the environment. */
final class TemporalConnectionTest extends TestCase
{
    private const CLOUD = 'my-ns.a1b2c.tmprl.cloud:7233';

    public function testUsesNoTlsForALocalDevServer(): void
    {
        $connection = new TemporalConnection(['TEMPORAL_ADDRESS' => 'localhost:7233']);

        self::assertSame([], $connection->roadRunnerOptions());
        self::assertSame('no TLS', $connection->describe());
    }

    public function testTurnsOnTlsWithoutACertificateForAnApiKey(): void
    {
        $connection = new TemporalConnection(['TEMPORAL_ADDRESS' => self::CLOUD, 'TEMPORAL_API_KEY' => 'secret-key']);

        self::assertSame(
            ['-o', 'temporal.tls.use_h2c=true', '-o', 'temporal.tls.server_name=my-ns.a1b2c.tmprl.cloud'],
            $connection->roadRunnerOptions(),
        );
        self::assertSame('API key over TLS', $connection->describe());
    }

    public function testNeverPutsTheApiKeyInTheOptionsOrTheDescription(): void
    {
        $connection = new TemporalConnection(['TEMPORAL_ADDRESS' => self::CLOUD, 'TEMPORAL_API_KEY' => 'secret-key']);

        self::assertStringNotContainsString('secret', \implode(' ', $connection->roadRunnerOptions()));
        self::assertStringNotContainsString('secret', $connection->describe());
    }

    public function testUsesTheClientCertificateForMtls(): void
    {
        $connection = new TemporalConnection([
            'TEMPORAL_ADDRESS' => self::CLOUD,
            'TEMPORAL_TLS_CLIENT_CERT_PATH' => '/certs/client.pem',
            'TEMPORAL_TLS_CLIENT_KEY_PATH' => '/certs/client.key',
        ]);

        self::assertSame(
            [
                '-o', 'temporal.tls.cert=/certs/client.pem',
                '-o', 'temporal.tls.key=/certs/client.key',
                '-o', 'temporal.tls.server_name=my-ns.a1b2c.tmprl.cloud',
            ],
            $connection->roadRunnerOptions(),
        );
        self::assertSame('mTLS', $connection->describe());
    }

    public function testReadsAnEmptyValueAsUnset(): void
    {
        $connection = new TemporalConnection(['TEMPORAL_API_KEY' => '', 'TEMPORAL_TLS_CLIENT_CERT_PATH' => '']);

        self::assertSame([], $connection->roadRunnerOptions());
    }
}
