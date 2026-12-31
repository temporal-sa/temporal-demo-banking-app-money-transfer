package banking;

import static org.junit.jupiter.api.Assertions.assertEquals;

import banking.BugWorkerManager.BugQueue;
import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.client.WorkflowClient;
import io.temporal.client.WorkflowOptions;
import io.temporal.client.WorkflowStub;
import io.temporal.testing.TestWorkflowEnvironment;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;

class BugWorkerManagerTest {
    private static final TransferInput SMALL = new TransferInput(100, "ACC-001", "ACC-002");

    /** The API as the manager sees it: a list the test sets, and the reports it gets back. */
    static class FakeControl implements BugWorkerManager.Control {
        volatile List<BugQueue> queues = List.of();
        final List<String> reports = new CopyOnWriteArrayList<>();

        @Override
        public List<BugQueue> bugQueues() {
            return queues;
        }

        @Override
        public void reportWorker(String taskQueue, String identity, String version, String state) {
            reports.add(taskQueue + " " + identity.substring(0, identity.indexOf('@')) + " " + state);
        }
    }

    private TestWorkflowEnvironment env;
    private AccountTransferWorkflowTest.FakeActivities activities;
    private FakeControl control;
    private BugWorkerManager manager;

    @BeforeEach
    void setUp() {
        env = TestWorkflowEnvironment.newInstance();
        env.start();
        activities = new AccountTransferWorkflowTest.FakeActivities();
        control = new FakeControl();
        manager = new BugWorkerManager(env.getWorkflowClient(), activities, control);
    }

    @AfterEach
    void tearDown() {
        manager.close();
        env.close();
    }

    private AccountTransferWorkflowRecoverableFailure startOn(String queue) {
        AccountTransferWorkflowRecoverableFailure workflow = env.getWorkflowClient().newWorkflowStub(
                AccountTransferWorkflowRecoverableFailure.class,
                WorkflowOptions.newBuilder().setTaskQueue(queue).build());
        WorkflowClient.start(workflow::transfer, SMALL);
        return workflow;
    }

    @Test
    void deployingTheFixedWorkerFinishesTheStuckTransfer() throws Exception {
        control.queues = List.of(new BugQueue("bug-alice", "v1"));
        manager.sync();
        AccountTransferWorkflowRecoverableFailure workflow = startOn("bug-alice");
        env.sleep(Duration.ofSeconds(30));
        assertEquals(List.of("validate", "withdraw"), activities.calls, "stuck on the bug after the withdrawal");

        control.queues = List.of(new BugQueue("bug-alice", "v2"));
        manager.sync();
        TransferResult result = WorkflowStub.fromTyped(workflow).getResult(TransferResult.class);

        assertEquals(new TransferResult("CONF-W", "CONF-D"), result);
        // The fixed Worker replayed validate and withdraw from history: neither ran again.
        assertEquals(List.of("validate", "withdraw", "deposit", "sendNotification"), activities.calls);
        // The old Worker stopped before the new one started.
        assertEquals(List.of("bug-alice v1-bug started", "bug-alice v1-bug stopped", "bug-alice v2-fixed started"),
                control.reports);
    }

    @Test
    void oneBrowsersDeployLeavesAnothersWorkerAlone() throws Exception {
        control.queues = List.of(new BugQueue("bug-alice", "v1"), new BugQueue("bug-bob", "v1"));
        manager.sync();

        control.queues = List.of(new BugQueue("bug-alice", "v2"), new BugQueue("bug-bob", "v1"));
        manager.sync();

        assertEquals(Map.of("bug-alice", "v2", "bug-bob", "v1"), manager.running());
        assertEquals(1, control.reports.stream().filter(r -> r.startsWith("bug-bob")).count(),
                "bob's Worker was started once and never stopped");
    }

    @Test
    void aQueueThatDropsOffTheListStopsItsWorker() throws Exception {
        control.queues = List.of(new BugQueue("bug-alice", "v1"));
        manager.sync();

        control.queues = List.of();
        manager.sync();

        assertEquals(Map.of(), manager.running());
        assertEquals("bug-alice v1-bug stopped", control.reports.get(control.reports.size() - 1));
    }
}
