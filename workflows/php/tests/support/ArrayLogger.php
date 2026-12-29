<?php

declare(strict_types=1);

namespace Banking\Tests;

use Psr\Log\AbstractLogger;

/** Keeps every log line, for the tests to read. */
final class ArrayLogger extends AbstractLogger
{
    /** @var list<string> */
    public array $lines = [];

    public function log($level, string|\Stringable $message, array $context = []): void
    {
        $this->lines[] = "{$level} {$message}";
    }
}
