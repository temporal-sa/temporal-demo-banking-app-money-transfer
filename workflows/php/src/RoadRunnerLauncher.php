<?php

declare(strict_types=1);

namespace Banking;

/**
 * Starts each Bug in Workflow Worker as its own RoadRunner process.
 *
 * RoadRunner fixes a process's Task Queues when it starts, so a Worker that
 * can be started, swapped and stopped on its own needs a RoadRunner process of
 * its own. The process runs worker.php with .rr.bug.yaml, and worker.php reads
 * the queue, version and identity from the BANKING_BUG_* variables set here.
 */
final class RoadRunnerLauncher implements BugWorkerLauncher
{
    /**
     * @param list<string> $command the command that starts RoadRunner, such as ['rr', 'serve', '-c', '.rr.bug.yaml']
     * @param array<string, string> $env extra environment variables for each Worker
     * @param ?BugWorkerPidFile $pidFile where to record each Worker's process ID, so a later run can stop leftovers
     * @param ?string $rpcDir where each Worker's RPC socket goes; null leaves RPC to the config
     * @param ?string $logPath a file each Worker appends its log to; null for this process's STDERR
     */
    public function __construct(
        private readonly array $command,
        private readonly string $workingDir,
        private readonly array $env = [],
        private readonly ?BugWorkerPidFile $pidFile = null,
        private readonly ?string $rpcDir = null,
        private readonly ?string $logPath = null,
    ) {}

    /**
     * The output of the RoadRunner process that runs this script as a
     * service, as a path, for the Workers' logs. Null where there is no
     * /proc (macOS): the Workers then write to this script's STDERR.
     *
     * RoadRunner reads a service's output through a pipe. When the service
     * dies, RoadRunner waits until every process that holds that pipe has
     * closed it, or until timeout_stop_sec, before it starts the service
     * again. A Worker that writes to this script's STDERR holds that pipe, so
     * if this script is killed, the restart that stops the Worker would come
     * timeout_stop_sec late. Writing to RoadRunner's own output instead (the
     * container log in Docker) avoids that.
     *
     * Also null when RoadRunner's output is a socket, as under systemd with
     * journald: a socket can't be opened by its /proc path.
     */
    public static function parentLogPath(): ?string
    {
        $path = '/proc/' . \posix_getppid() . '/fd/2';
        $target = @\readlink($path);
        if ($target === false || \str_starts_with($target, 'socket:')) {
            return null;
        }
        return $path;
    }

    public function start(string $taskQueue, string $version, string $identity): BugWorkerProcess
    {
        // The Worker gets this process's environment, without the variables
        // RoadRunner set for this process: they name this process's RPC socket.
        $env = \array_filter(
            \getenv(),
            static fn(string $name): bool => !\str_starts_with($name, 'RR_'),
            ARRAY_FILTER_USE_KEY,
        );
        $env = [
            ...$env,
            ...$this->env,
            'BANKING_BUG_QUEUE' => $taskQueue,
            'BANKING_BUG_VERSION' => $version,
            'BANKING_BUG_IDENTITY' => $identity,
        ];

        // Each Worker gets an RPC socket of its own, so an SDK call that uses
        // RPC, such as an Activity heartbeat, reaches this Worker's RoadRunner
        // and not the main one. The name is short: socket paths are limited.
        $command = $this->command;
        if ($this->rpcDir !== null) {
            $socket = $this->rpcDir . '/rr-bug-' . \substr(\md5($taskQueue), 0, 12) . '.sock';
            // Left by a Worker that was killed: nothing else uses this queue's socket.
            @\unlink($socket);
            $command = [...$command, '-o', "rpc.listen=unix://{$socket}"];
        }

        // RoadRunner's log goes to $logPath (see parentLogPath()), or else to
        // this process's STDERR. Nothing goes to STDOUT, which RoadRunner may
        // be reading. PHP can't open a /proc/<pid>/fd path, so a shell opens it
        // and then runs RoadRunner in its place, in the same process. The
        // shell starts with this process's STDERR, so if it can't open
        // $logPath or can't find RoadRunner, that error still shows.
        if ($this->logPath !== null) {
            $command = ['/bin/sh', '-c', 'exec "$@" >>"$0" 2>&1', $this->logPath, ...$command];
        }
        $process = \proc_open(
            $command,
            [0 => ['file', '/dev/null', 'r'], 1 => \STDERR, 2 => \STDERR],
            $pipes,
            $this->workingDir,
            $env,
        );
        if ($process === false) {
            throw new \RuntimeException('Unable to start ' . \implode(' ', $command));
        }
        $pid = (int) \proc_get_status($process)['pid'];
        $this->pidFile?->add($pid);
        return new RoadRunnerProcess($process, $pid, $this->pidFile);
    }
}

/** One Bug in Workflow Worker's RoadRunner process. */
final class RoadRunnerProcess implements BugWorkerProcess
{
    private const SIGKILL = 9;
    private const SIGTERM = 15;

    private bool $running = true;

    /** @param resource $process */
    public function __construct(
        private $process,
        private readonly int $pid = 0,
        private readonly ?BugWorkerPidFile $pidFile = null,
    ) {}

    public function isRunning(): bool
    {
        if ($this->running && !\proc_get_status($this->process)['running']) {
            $this->running = false;
            \proc_close($this->process);
            $this->pidFile?->remove($this->pid);
        }
        return $this->running;
    }

    public function requestStop(): void
    {
        // RoadRunner stops its Temporal Worker gracefully on SIGTERM.
        if ($this->isRunning()) {
            \proc_terminate($this->process, self::SIGTERM);
        }
    }

    public function wait(float $seconds): void
    {
        $deadline = \microtime(true) + $seconds;
        while ($this->isRunning() && \microtime(true) < $deadline) {
            \usleep(20_000);
        }
        $this->kill();
    }

    public function kill(): void
    {
        if ($this->isRunning()) {
            \proc_terminate($this->process, self::SIGKILL);
            while ($this->isRunning()) {
                \usleep(10_000);
            }
        }
    }
}

/**
 * The process IDs of the running Bug in Workflow Workers, in a file.
 *
 * If bug_workers.php dies without stopping its Workers (a fatal error, or
 * SIGKILL), they keep polling. RoadRunner then starts bug_workers.php again,
 * which would start a second Worker on every queue, so v1 and v2 could poll
 * the same queue. So bug_workers.php first stops the Workers listed here.
 */
final class BugWorkerPidFile
{
    private const SIGKILL = 9;
    private const SIGTERM = 15;

    /**
     * @param string $marker text that a Worker's command line contains, so a
     *        process ID that the system has since given to another program is
     *        left alone
     */
    public function __construct(
        private readonly string $path,
        private readonly string $marker = '.rr.bug.yaml',
    ) {}

    /** One file per user, in the temporary directory. */
    public static function default(): self
    {
        return new self(\sys_get_temp_dir() . '/banking-bug-workers-' . \posix_getuid() . '.pids');
    }

    public function add(int $pid): void
    {
        \file_put_contents($this->path, "{$pid}\n", FILE_APPEND | LOCK_EX);
    }

    public function remove(int $pid): void
    {
        $left = \array_filter($this->pids(), static fn(int $p): bool => $p !== $pid);
        \file_put_contents($this->path, \implode('', \array_map(static fn(int $p): string => "{$p}\n", $left)), LOCK_EX);
    }

    /** @return list<int> */
    public function pids(): array
    {
        $lines = @\file($this->path, FILE_IGNORE_NEW_LINES | FILE_SKIP_EMPTY_LINES) ?: [];
        return \array_values(\array_map('intval', $lines));
    }

    /**
     * Stops the Workers a previous run left behind: SIGTERM, then SIGKILL
     * after $graceSeconds. Then empties the file.
     *
     * @return list<int> the process IDs it stopped
     */
    public function stopLeftovers(float $graceSeconds = 3.0): array
    {
        $leftovers = \array_values(\array_filter($this->pids(), $this->isWorker(...)));
        foreach ($leftovers as $pid) {
            \posix_kill($pid, self::SIGTERM);
        }
        $deadline = \microtime(true) + $graceSeconds;
        while (\array_filter($leftovers, $this->isWorker(...)) !== [] && \microtime(true) < $deadline) {
            \usleep(50_000);
        }
        foreach (\array_filter($leftovers, $this->isWorker(...)) as $pid) {
            \posix_kill($pid, self::SIGKILL);
        }
        \file_put_contents($this->path, '', LOCK_EX);
        return $leftovers;
    }

    /** Whether $pid is a live process whose command line has the marker. */
    private function isWorker(int $pid): bool
    {
        if ($pid <= 1 || !\posix_kill($pid, 0)) {
            return false;
        }
        if (\is_readable("/proc/{$pid}/cmdline")) {
            // Linux. A finished process that isn't reaped yet has an empty one.
            $command = \str_replace("\0", ' ', (string) @\file_get_contents("/proc/{$pid}/cmdline"));
        } else {
            $command = (string) \shell_exec('ps -o command= -p ' . $pid);
        }
        return \str_contains($command, $this->marker);
    }
}
