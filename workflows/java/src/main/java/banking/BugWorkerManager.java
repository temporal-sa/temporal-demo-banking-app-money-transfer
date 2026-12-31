package banking;

import io.temporal.client.WorkflowClient;
import io.temporal.worker.Worker;
import io.temporal.worker.WorkerFactory;
import io.temporal.worker.WorkerFactoryOptions;
import io.temporal.worker.WorkerOptions;
import java.lang.management.ManagementFactory;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;

/**
 * Runs the Bug in Workflow scenario's Workers: one per browser, each on that browser's own Task
 * Queue, so "Deploy code fix" in one browser changes only that browser's Worker.
 *
 * <p>Every couple of seconds it asks the API which queues to run and with which version of the
 * code: v1 has the bug, v2 has the fix. For a new queue it starts a Worker. When a queue's version
 * changes, it stops the old Worker before it starts the new one, so the two versions never poll
 * the same queue at once. When a queue drops off the list, it stops its Worker.
 *
 * <p>Each Worker has its own WorkerFactory: shutting down a factory stops every Worker in it, and a
 * started factory can't take new Workers. The main Worker, on the shared queue, isn't touched.
 */
public final class BugWorkerManager implements AutoCloseable {
    static final String BUG = "v1";
    static final String FIXED = "v2";

    /** One queue to run, as the API lists it. */
    public record BugQueue(String taskQueue, String version) {}

    /** The API, as the manager uses it. */
    public interface Control {
        List<BugQueue> bugQueues() throws Exception;

        void reportWorker(String taskQueue, String identity, String version, String state);
    }

    private record Running(String version, String identity, WorkerFactory factory) {}

    private final WorkflowClient client;
    private final TransferActivities activities;
    private final Control control;
    private final Map<String, Running> running = new HashMap<>();
    private final ScheduledExecutorService loop = Executors.newSingleThreadScheduledExecutor(r -> {
        Thread t = new Thread(r, "bug-worker-manager");
        t.setDaemon(true);
        return t;
    });

    public BugWorkerManager(WorkflowClient client, TransferActivities activities, Control control) {
        this.client = client;
        this.activities = activities;
        this.control = control;
    }

    /** Checks the API every two seconds, on a background thread. */
    public void start() {
        loop.scheduleWithFixedDelay(this::syncQuietly, 0, 2, TimeUnit.SECONDS);
    }

    private void syncQuietly() {
        try {
            sync();
        } catch (Exception e) {
            // The API may be restarting; the next check tries again.
            System.err.println("Bug in Workflow Workers: couldn't check the API: " + e.getMessage());
        }
    }

    /** One check: start, swap and stop Workers to match the API's list. */
    synchronized void sync() throws Exception {
        Map<String, String> wanted = new HashMap<>();
        for (BugQueue q : control.bugQueues()) {
            wanted.put(q.taskQueue(), q.version());
        }
        Set<String> queues = new HashSet<>(running.keySet());
        for (String queue : queues) {
            String version = wanted.get(queue);
            if (version == null || !version.equals(running.get(queue).version())) {
                stop(queue);
            }
        }
        for (Map.Entry<String, String> q : wanted.entrySet()) {
            if (!running.containsKey(q.getKey())) {
                start(q.getKey(), q.getValue());
            }
        }
    }

    /** The queues running now, with their versions. */
    synchronized Map<String, String> running() {
        Map<String, String> versions = new HashMap<>();
        running.forEach((queue, r) -> versions.put(queue, r.version()));
        return versions;
    }

    private void start(String queue, String version) {
        String identity = (FIXED.equals(version) ? "v2-fixed@" : "v1-bug@")
                + ManagementFactory.getRuntimeMXBean().getName();
        // Small pools and few pollers: one browser's transfers need little, and each of these
        // Workers holds open long polls to Temporal, up to BANKING_MAX_BUG_WORKERS of them per process.
        WorkerFactory factory = WorkerFactory.newInstance(client, WorkerFactoryOptions.newBuilder()
                .setWorkflowCacheSize(10)
                .setMaxWorkflowThreadCount(20)
                .build());
        Worker worker = factory.newWorker(queue, WorkerOptions.newBuilder()
                .setIdentity(identity)
                .setMaxConcurrentWorkflowTaskExecutionSize(2)
                .setMaxConcurrentActivityExecutionSize(5)
                .setMaxConcurrentWorkflowTaskPollers(2)
                .setMaxConcurrentActivityTaskPollers(1)
                .build());
        worker.registerWorkflowImplementationTypes(FIXED.equals(version)
                ? AccountTransferWorkflowRecoverableFailureFixedImpl.class
                : AccountTransferWorkflowRecoverableFailureImpl.class);
        worker.registerActivitiesImplementations(activities);
        factory.start();
        running.put(queue, new Running(version, identity, factory));
        control.reportWorker(queue, identity, version, "started");
        System.out.println("Bug in Workflow: started Worker " + identity + " on " + queue);
    }

    private void stop(String queue) {
        Running r = running.remove(queue);
        r.factory().shutdown();
        r.factory().awaitTermination(5, TimeUnit.SECONDS);
        if (!r.factory().isTerminated()) {
            r.factory().shutdownNow();
            r.factory().awaitTermination(5, TimeUnit.SECONDS);
        }
        control.reportWorker(queue, r.identity(), r.version(), "stopped");
        System.out.println("Bug in Workflow: stopped Worker " + r.identity() + " on " + queue);
    }

    @Override
    public synchronized void close() {
        loop.shutdownNow();
        for (String queue : new HashSet<>(running.keySet())) {
            stop(queue);
        }
    }
}
