<?php

declare(strict_types=1);

// Starts the main Worker: RoadRunner with .rr.yaml, plus the TLS settings that
// Temporal Cloud needs when TEMPORAL_API_KEY or a client certificate is set
// (see src/TemporalConnection.php). For a local dev server,
// `rr serve -c .rr.yaml` does the same.
//
// RoadRunner replaces this process, keeping its process ID, so it gets the
// signals sent to it, such as SIGTERM from `docker stop`.

use Banking\StderrLogger;
use Banking\TemporalConnection;

require __DIR__ . '/vendor/autoload.php';

// This script changes to its own folder before it starts RoadRunner, so make
// relative certificate and key paths absolute first, while they still point
// at the right files.
foreach (['TEMPORAL_TLS_CLIENT_CERT_PATH', 'TEMPORAL_TLS_CLIENT_KEY_PATH'] as $name) {
    $path = \trim((string) \getenv($name));
    if ($path !== '' && \file_exists($path)) {
        \putenv("{$name}=" . \realpath($path));
    }
}

$connection = TemporalConnection::fromEnvironment();
(new StderrLogger())->info('Connecting to Temporal with ' . $connection->describe());

$rr = \getenv('BANKING_RR_BINARY') ?: 'rr';
if (!\str_contains($rr, '/')) {
    // pcntl_exec needs a path: look the name up on PATH.
    foreach (\explode(':', \getenv('PATH') ?: '') as $dir) {
        if ($dir !== '' && \is_executable("{$dir}/{$rr}")) {
            $rr = "{$dir}/{$rr}";
            break;
        }
    }
} elseif (\file_exists($rr)) {
    // A path, maybe relative: make it absolute before the chdir below, also
    // for bug_workers.php, which starts the same binary.
    $rr = \realpath($rr);
    \putenv("BANKING_RR_BINARY={$rr}");
}

\chdir(__DIR__);
\pcntl_exec($rr, ['serve', '-c', '.rr.yaml', ...$connection->roadRunnerOptions()]);
// pcntl_exec returns only when it couldn't start RoadRunner.
\fwrite(\STDERR, "Unable to start {$rr}: " . \pcntl_strerror(\pcntl_get_last_error()) . "\n");
exit(1);
