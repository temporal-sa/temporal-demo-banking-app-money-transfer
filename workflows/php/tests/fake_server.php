<?php

declare(strict_types=1);

// A fake of the app's internal API and its fake bank, for the tests. It keeps
// connections open between requests, so the tests can see a client reuse
// them, and can leave a request unanswered.
//
//   php fake_server.php <port> <calls.jsonl> <rules.json>
//
// Each call is appended to calls.jsonl as {method, path, body, port}, where
// port is the client's port: one port per connection.
//
// The rules say how to answer: {"bank": [reply, ...], "api": reply}. A reply
// is {"status": 200, "body": "..."} or "hang" (never answer). The bank replies
// are used in turn, and the last one repeats. Without a bank rule, the server
// acts like the app's fake bank: a confirmation ID for each call, and a 422
// for a deposit to ACC-999. Without an api rule, every other call gets 200.

[, $port, $callsFile, $rulesFile] = $argv + [null, '0', '/dev/null', null];
$rules = $rulesFile === null ? [] : (\json_decode((string) \file_get_contents($rulesFile), true) ?: []);
$bankReplies = $rules['bank'] ?? null;
$apiReply = $rules['api'] ?? ['status' => 200, 'body' => '{"ok":true}'];

$server = \stream_socket_server("tcp://127.0.0.1:{$port}", $errno, $error);
if ($server === false) {
    \fwrite(\STDERR, "fake server: {$error}\n");
    exit(1);
}

/** @var array<int, array{socket: resource, buffer: string, port: int}> $clients */
$clients = [];
$confirmations = 0;

$answer = static function ($socket, array|string $reply): void {
    if ($reply === 'hang') {
        return;
    }
    $body = (string) $reply['body'];
    $head = "HTTP/1.1 {$reply['status']} X\r\nContent-Type: application/json\r\nContent-Length: " . \strlen($body)
        . "\r\nConnection: keep-alive\r\n\r\n";
    \stream_set_blocking($socket, true);
    @\fwrite($socket, $head . $body);
    \stream_set_blocking($socket, false);
};

$replyTo = static function (string $method, string $path, string $body) use (&$bankReplies, $apiReply, &$confirmations): array|string {
    if (!\str_starts_with($path, '/api/internal/bank/')) {
        return $apiReply;
    }
    if ($bankReplies !== null) {
        return \count($bankReplies) > 1 ? \array_shift($bankReplies) : $bankReplies[0];
    }
    $request = \json_decode($body, true) ?: [];
    if (\str_starts_with($path, '/api/internal/bank/deposit/') && ($request['account'] ?? '') === 'ACC-999') {
        return ['status' => 422, 'body' => '{"detail":"Account is invalid"}'];
    }
    ++$confirmations;
    return ['status' => 200, 'body' => \json_encode(['status' => 'ok', 'confirmation_id' => "CONF-{$confirmations}"])];
};

while (true) {
    $read = [$server, ...\array_column($clients, 'socket')];
    $write = $except = null;
    if (\stream_select($read, $write, $except, 1) === false) {
        continue;
    }
    foreach ($read as $socket) {
        if ($socket === $server) {
            $client = @\stream_socket_accept($server, 0, $peer);
            if ($client !== false) {
                \stream_set_blocking($client, false);
                $clients[(int) $client] = [
                    'socket' => $client,
                    'buffer' => '',
                    'port' => (int) \substr((string) \strrchr((string) $peer, ':'), 1),
                ];
            }
            continue;
        }
        $id = (int) $socket;
        $data = @\fread($socket, 65536);
        if ($data === '' || $data === false) {
            if (\feof($socket)) {
                \fclose($socket);
                unset($clients[$id]);
            }
            continue;
        }
        $clients[$id]['buffer'] .= $data;

        // Answer each complete request in the buffer.
        while (($end = \strpos($clients[$id]['buffer'], "\r\n\r\n")) !== false) {
            $head = \substr($clients[$id]['buffer'], 0, $end);
            $length = \preg_match('/^content-length:\s*(\d+)/mi', $head, $m) === 1 ? (int) $m[1] : 0;
            if (\strlen($clients[$id]['buffer']) < $end + 4 + $length) {
                break;
            }
            $body = \substr($clients[$id]['buffer'], $end + 4, $length);
            $clients[$id]['buffer'] = \substr($clients[$id]['buffer'], $end + 4 + $length);
            [$method, $path] = \explode(' ', \strtok($head, "\r\n")) + ['', ''];

            \file_put_contents(
                $callsFile,
                \json_encode(['method' => $method, 'path' => $path, 'body' => $body, 'port' => $clients[$id]['port']]) . "\n",
                FILE_APPEND | LOCK_EX,
            );
            $answer($socket, $replyTo($method, $path, $body));
        }
    }
}
