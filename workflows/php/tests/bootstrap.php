<?php

declare(strict_types=1);

// Starts what the tests need, once per PHPUnit run:
// - a fake of the app's API and bank, for the Activities that the test Worker runs for real;
// - Temporal's test server, with time skipping (./temporal-test-server);
// - RoadRunner with the test Worker (tests/worker.test.php).

use Banking\Tests\FakeServer;
use Banking\Tests\Fixtures;
use Grpc\ChannelCredentials;
use Temporal\Api\Enums\V1\IndexedValueType;
use Temporal\Api\Operatorservice\V1\AddSearchAttributesRequest;
use Temporal\Api\Operatorservice\V1\OperatorServiceClient;
use Temporal\Testing\Environment;
use Temporal\Testing\TemporalServer;

require __DIR__ . '/../vendor/autoload.php';

Fixtures::$api = new FakeServer();

$environment = Environment::create();
$environment->startTemporalTestServer(30);

// The Workflow sets the Step Search Attribute; the server must know it.
$operator = new OperatorServiceClient(TemporalServer::address(), ['credentials' => ChannelCredentials::createInsecure()]);
[, $status] = $operator->AddSearchAttributes(
    (new AddSearchAttributesRequest())
        ->setNamespace('default')
        ->setSearchAttributes(['Step' => IndexedValueType::INDEXED_VALUE_TYPE_KEYWORD]),
)->wait();
if ($status->code !== 0) {
    \fwrite(\STDERR, "Unable to add the Step Search Attribute: {$status->details}\n");
    exit(1);
}

$environment->startRoadRunner(
    ['rr', 'serve', '-c', __DIR__ . '/.rr.test.yaml', '-w', __DIR__],
    30,
    ['BANKING_BACKEND_URL' => Fixtures::$api->url],
    __DIR__ . '/.rr.test.yaml',
);

\register_shutdown_function(static function () use ($environment): void {
    $environment->stop();
    Fixtures::$api->stop();
});
