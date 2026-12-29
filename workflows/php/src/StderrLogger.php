<?php

declare(strict_types=1);

namespace Banking;

use Psr\Log\AbstractLogger;

/**
 * Logs one line per record to STDERR. RoadRunner reads a PHP worker's STDOUT
 * as its protocol, so nothing may write there.
 */
final class StderrLogger extends AbstractLogger
{
    public function log($level, string|\Stringable $message, array $context = []): void
    {
        \fwrite(\STDERR, \sprintf("%s %s %s\n", \date(DATE_ATOM), \strtoupper((string) $level), $message));
    }
}
