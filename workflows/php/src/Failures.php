<?php

declare(strict_types=1);

namespace Banking;

use Temporal\DataConverter\DataConverter;
use Temporal\Exception\Failure\ApplicationFailure;
use Temporal\Exception\Failure\FailureConverter;

final class Failures
{
    /**
     * Returns $e, set to send only its message to Temporal.
     *
     * The PHP SDK sends an ApplicationFailure's message as "Type: message",
     * a blank line, then its flags, such as "nonRetryable=true". The Temporal
     * UI and the other SDKs' Workers show just the message, so this builds the
     * failure that Temporal receives and puts the plain message in it. The
     * type and nonRetryable stay as they are.
     *
     * Don't pass details: they would be encoded with the default converter,
     * not the Worker's (so not encrypted with ENCRYPT=1).
     */
    public static function plain(ApplicationFailure $e): ApplicationFailure
    {
        $failure = FailureConverter::mapExceptionToFailure($e, DataConverter::createDefault());
        $failure->setMessage($e->getOriginalMessage());
        $e->setFailure($failure);
        return $e;
    }
}
