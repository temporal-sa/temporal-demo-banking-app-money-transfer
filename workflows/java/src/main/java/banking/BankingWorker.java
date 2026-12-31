package banking;

import io.temporal.client.WorkflowClient;
import io.temporal.client.WorkflowClientOptions;
import io.temporal.common.converter.CodecDataConverter;
import io.temporal.common.converter.DefaultDataConverter;
import io.temporal.envconfig.ClientConfigProfile;
import io.temporal.envconfig.LoadClientConfigProfileOptions;
import io.temporal.serviceclient.WorkflowServiceStubs;
import io.temporal.worker.Worker;
import io.temporal.worker.WorkerFactory;
import java.io.IOException;
import java.util.List;
import java.util.concurrent.TimeUnit;

public final class BankingWorker {
    private BankingWorker() {}

    public static void main(String[] args) throws IOException {
        // Environment only: a developer's default CLI profile may point at a real Cloud namespace.
        ClientConfigProfile profile = ClientConfigProfile.load(
                LoadClientConfigProfileOptions.newBuilder().setDisableFile(true).build());

        WorkflowClientOptions.Builder clientOptions = WorkflowClientOptions.newBuilder(profile.toWorkflowClientOptions());
        if (EncryptionCodec.enabled()) {
            System.out.println("Encrypting payloads");
            clientOptions.setDataConverter(new CodecDataConverter(
                    DefaultDataConverter.newDefaultInstance(), List.of(new EncryptionCodec())));
        }

        WorkflowServiceStubs service = WorkflowServiceStubs.newServiceStubs(profile.toWorkflowServiceStubsOptions());
        WorkflowClient client = WorkflowClient.newInstance(service, clientOptions.build());

        String configured = System.getenv("TEMPORAL_TASK_QUEUE");
        String taskQueue = configured == null || configured.isEmpty() ? "MoneyTransfer" : configured;

        String backendUrl = System.getenv("BANKING_BACKEND_URL");
        BackendClient backend = new BackendClient(backendUrl);
        TransferActivitiesImpl activities = new TransferActivitiesImpl(backend, new BankClient(backendUrl));

        // The main Worker runs every scenario but Bug in Workflow, on the shared queue.
        WorkerFactory factory = WorkerFactory.newInstance(client);
        Worker worker = factory.newWorker(taskQueue);
        worker.registerWorkflowImplementationTypes(AccountTransferWorkflowImpl.class);
        worker.registerActivitiesImplementations(activities);
        factory.start();
        System.out.println("Java worker started, listening on task queue: " + taskQueue);

        // Bug in Workflow runs on each browser's own queue, with its own Worker.
        BugWorkerManager bugWorkers = new BugWorkerManager(client, activities, backend);
        bugWorkers.start();

        // On SIGTERM (a deploy, a Kubernetes rollout), stop polling and let in-flight tasks finish.
        Runtime.getRuntime().addShutdownHook(new Thread(() -> {
            bugWorkers.close();
            factory.shutdown();
            factory.awaitTermination(10, TimeUnit.SECONDS);
        }));
    }
}
