<?php

declare(strict_types=1);

namespace Banking\Tests;

use Symfony\Component\Process\Process;

/** Runs tests/fake_server.php in its own process: see that file for the rules. */
final class FakeServer
{
    public readonly string $url;
    private readonly string $callsFile;
    private readonly string $rulesFile;
    private readonly Process $process;

    public function __construct(array $rules = [], int $port = 0)
    {
        $port = $port ?: self::freePort();
        $this->url = "http://127.0.0.1:{$port}";
        $this->callsFile = \tempnam(\sys_get_temp_dir(), 'calls');
        // The rules go in a file: a 1MB reply is too big for a command line.
        $this->rulesFile = \tempnam(\sys_get_temp_dir(), 'rules');
        \file_put_contents($this->rulesFile, \json_encode((object) $rules));
        $this->process = new Process([
            \PHP_BINARY,
            __DIR__ . '/../fake_server.php',
            (string) $port,
            $this->callsFile,
            $this->rulesFile,
        ]);
        $this->process->start();
        $deadline = \microtime(true) + 5;
        while (@\fsockopen('127.0.0.1', $port) === false) {
            if (\microtime(true) > $deadline || !$this->process->isRunning()) {
                throw new \RuntimeException('The fake server did not start: ' . $this->process->getErrorOutput());
            }
            \usleep(20_000);
        }
    }

    /**
     * The calls so far, in order.
     *
     * @return list<array{method: string, path: string, body: string, port: int}>
     */
    public function calls(): array
    {
        $lines = \file($this->callsFile, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES) ?: [];
        return \array_map(static fn(string $line): array => \json_decode($line, true), $lines);
    }

    /** @return list<array{method: string, path: string, body: string, port: int}> */
    public function bankCalls(): array
    {
        return \array_values(\array_filter(
            $this->calls(),
            static fn(array $call): bool => \str_starts_with($call['path'], '/api/internal/bank/'),
        ));
    }

    public function stop(): void
    {
        $this->process->stop(0);
        @\unlink($this->callsFile);
        @\unlink($this->rulesFile);
    }

    public static function freePort(): int
    {
        $socket = \stream_socket_server('tcp://127.0.0.1:0');
        $name = \stream_socket_get_name($socket, false);
        \fclose($socket);
        return (int) \substr((string) \strrchr($name, ':'), 1);
    }
}
