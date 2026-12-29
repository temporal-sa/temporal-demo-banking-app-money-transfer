<?php

declare(strict_types=1);

namespace Banking\Tests;

/** What tests/bootstrap.php starts and the tests share. */
final class Fixtures
{
    /** The fake API and bank that the test Worker's real Activities call. */
    public static FakeServer $api;

    /** Task Queues of the test Worker (tests/worker.test.php). */
    public const FAKES = 'test-fakes';
    public const REAL = 'test-real';
    public const BUG_V1 = 'test-bug-v1';
    public const BUG_V2 = 'test-bug-v2';
    public const CANCEL = 'test-cancel';
}
