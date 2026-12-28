//! The Bug in Workflow Worker manager, on a Temporal dev server.

mod common;

use std::{
    collections::HashMap,
    future::Future,
    sync::{Arc, Mutex},
    time::Duration,
};

use banking_worker::{
    activities::Activities,
    backend::{BackendClient, BugQueue, Event},
    bank::BankClient,
    bug_workers::{BUG_VERSION, BugControl, BugWorkerManager, FIXED_VERSION},
    bug_workflow::AccountTransferWorkflowRecoverableFailure,
    types::TransferResult,
};
use common::{dev_server, fake_api, runtime, small};
use temporalio_client::{
    Client, WorkflowDescribeOptions, WorkflowExecutionStatus, WorkflowGetResultOptions,
    WorkflowStartOptions,
};
use wiremock::MockServer;

async fn local<F: Future>(test: F) -> F::Output {
    tokio::task::LocalSet::new().run_until(test).await
}

/// Stands in for the API: it serves the queue list the test sets, and keeps
/// the reports as "<queue> <identity prefix> <state>".
#[derive(Clone, Default)]
struct FakeControl {
    queues: Arc<Mutex<Vec<BugQueue>>>,
    reports: Arc<Mutex<Vec<String>>>,
    /// When set, the queue list fails with this error.
    error: Arc<Mutex<Option<String>>>,
    /// How long each "started" report takes, to stand in for a slow API.
    report_delay: Arc<Mutex<Duration>>,
}

impl FakeControl {
    fn fail(&self, error: &str) {
        *self.error.lock().unwrap() = Some(error.to_string());
    }

    fn slow_reports(&self, delay: Duration) {
        *self.report_delay.lock().unwrap() = delay;
    }

    fn set(&self, queues: &[(&str, &str)]) {
        *self.queues.lock().unwrap() = queues
            .iter()
            .map(|(task_queue, version)| BugQueue {
                task_queue: task_queue.to_string(),
                version: version.to_string(),
            })
            .collect();
    }

    fn sent(&self) -> Vec<String> {
        self.reports.lock().unwrap().clone()
    }
}

impl BugControl for FakeControl {
    async fn bug_queues(&self) -> Result<Vec<BugQueue>, String> {
        if let Some(error) = self.error.lock().unwrap().clone() {
            return Err(error);
        }
        Ok(self.queues.lock().unwrap().clone())
    }

    async fn report_worker(&self, task_queue: &str, identity: &str, _version: &str, state: &str) {
        if state == "started" {
            let delay = *self.report_delay.lock().unwrap();
            tokio::time::sleep(delay).await;
        }
        let prefix = identity.split('@').next().unwrap_or_default();
        self.reports
            .lock()
            .unwrap()
            .push(format!("{task_queue} {prefix} {state}"));
    }
}

fn manager(
    client: &Client,
    api: &MockServer,
    control: &FakeControl,
) -> BugWorkerManager<FakeControl> {
    let activities = Activities {
        backend: BackendClient::new(&api.uri()).unwrap(),
        bank: BankClient::new(&api.uri()).unwrap(),
    };
    BugWorkerManager::new(
        Arc::new(runtime()),
        client.clone(),
        activities,
        control.clone(),
    )
}

/// Counts the "running" events per step, and the bank calls per operation:
/// what a step that ran again would repeat.
async fn steps_run(api: &MockServer) -> HashMap<String, usize> {
    let mut ran = HashMap::new();
    for request in api.received_requests().await.unwrap() {
        let path = request.url.path();
        if path == "/api/internal/events" {
            let event: Event = serde_json::from_slice(&request.body).unwrap();
            if event.status == "running" {
                *ran.entry(event.step).or_default() += 1;
            }
        }
        if let Some(operation) = path.strip_prefix("/api/internal/bank/") {
            let operation = operation.split('/').next().unwrap();
            *ran.entry(format!("bank {operation}")).or_default() += 1;
        }
    }
    ran
}

#[tokio::test]
async fn deploying_the_fixed_worker_finishes_the_stuck_transfer() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let mut manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION)]);
        manager.sync().await.unwrap();

        let handle = env
            .client()
            .start_workflow(
                AccountTransferWorkflowRecoverableFailure::run,
                small(),
                WorkflowStartOptions::new("bug-alice", "transfer-alice").build(),
            )
            .await
            .unwrap();
        // Stuck on the bug after the withdrawal: Running, and its Workflow Task retrying.
        let mut stuck = false;
        for _ in 0..150 {
            let description = handle
                .describe(WorkflowDescribeOptions::default())
                .await
                .unwrap();
            let attempt = description
                .raw()
                .pending_workflow_task
                .as_ref()
                .map_or(0, |task| task.attempt);
            if attempt >= 2 {
                assert_eq!(description.status(), WorkflowExecutionStatus::Running);
                stuck = true;
                break;
            }
            tokio::time::sleep(Duration::from_millis(200)).await;
        }
        assert!(stuck, "the transfer never got stuck on the bug");

        control.set(&[("bug-alice", FIXED_VERSION)]);
        manager.sync().await.unwrap();
        let result: TransferResult = tokio::time::timeout(
            Duration::from_secs(60),
            handle.get_result(WorkflowGetResultOptions::default()),
        )
        .await
        .expect("the transfer finishes after the fix")
        .unwrap();

        assert!(
            !result.withdrawal_id.is_empty() && !result.deposit_id.is_empty(),
            "{result:?}"
        );
        // The fixed Worker replayed validate and withdraw from history: neither ran again.
        let want: HashMap<String, usize> = [
            ("validate", 1),
            ("withdraw", 1),
            ("deposit", 1),
            ("bank withdraw", 1),
            ("bank deposit", 1),
        ]
        .into_iter()
        .map(|(step, count)| (step.to_string(), count))
        .collect();
        assert_eq!(steps_run(&api).await, want);
        // The old Worker stopped before the new one started.
        assert_eq!(
            control.sent(),
            [
                "bug-alice v1-bug started",
                "bug-alice v1-bug stopped",
                "bug-alice v2-fixed started"
            ]
        );

        control.set(&[]);
        manager.sync().await.unwrap();
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn one_browsers_deploy_leaves_anothers_worker_alone() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let mut manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION), ("bug-bob", BUG_VERSION)]);
        manager.sync().await.unwrap();

        control.set(&[("bug-alice", FIXED_VERSION), ("bug-bob", BUG_VERSION)]);
        manager.sync().await.unwrap();

        let want: HashMap<String, String> =
            [("bug-alice", FIXED_VERSION), ("bug-bob", BUG_VERSION)]
                .into_iter()
                .map(|(queue, version)| (queue.to_string(), version.to_string()))
                .collect();
        assert_eq!(manager.running(), want);
        let bob = control
            .sent()
            .iter()
            .filter(|report| report.starts_with("bug-bob"))
            .count();
        assert_eq!(bob, 1, "bob's Worker started once and never stopped");

        control.set(&[]);
        manager.sync().await.unwrap();
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_queue_that_drops_off_the_list_stops_its_worker() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let mut manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION)]);
        manager.sync().await.unwrap();

        control.set(&[]);
        manager.sync().await.unwrap();

        assert!(
            manager.running().is_empty(),
            "running = {:?}",
            manager.running()
        );
        assert_eq!(control.sent().last().unwrap(), "bug-alice v1-bug stopped");
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn run_stops_every_worker_at_once_when_shutdown_completes() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION), ("bug-bob", FIXED_VERSION)]);
        let (stop, stop_requested) = tokio::sync::oneshot::channel::<()>();
        let run = tokio::task::spawn_local(manager.run(stop_requested));
        for _ in 0..100 {
            if control.sent().len() == 2 {
                break;
            }
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        assert_eq!(control.sent().len(), 2, "Run never started both Workers");

        let started = std::time::Instant::now();
        let _ = stop.send(());
        run.await.unwrap();

        assert!(
            started.elapsed() < Duration::from_secs(5),
            "stopping took {:?}",
            started.elapsed()
        );
        let mut stopped: Vec<String> = control.sent().split_off(2);
        stopped.sort();
        assert_eq!(
            stopped,
            ["bug-alice v1-bug stopped", "bug-bob v2-fixed stopped"]
        );
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_worker_that_crashes_is_removed_and_reported_stopped() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let mut manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION)]);
        manager.sync().await.unwrap();
        assert_eq!(control.sent(), ["bug-alice v1-bug started"]);

        manager.crash_for_test("bug-alice");

        // The queue stays on the list: only the crash can stop this Worker.
        for _ in 0..100 {
            if control.sent().len() > 1 {
                break;
            }
            tokio::time::sleep(Duration::from_millis(100)).await;
            manager.sync().await.unwrap();
        }

        // The check that saw the crash removed the Worker, reported it, and
        // then started a new one for the queue still on the list.
        assert_eq!(
            control.sent(),
            [
                "bug-alice v1-bug started",
                "bug-alice v1-bug stopped",
                "bug-alice v1-bug started"
            ]
        );
        control.set(&[]);
        manager.sync().await.unwrap();
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_failed_check_leaves_the_workers_as_they_are() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let mut manager = manager(env.client(), &api, &control);
        control.set(&[("bug-alice", BUG_VERSION)]);
        manager.sync().await.unwrap();
        let before = manager.running();

        control.fail("GET /api/internal/bug-queues: 503");
        let result = manager.sync().await;

        assert!(result.is_err(), "sync returned {result:?}");
        assert_eq!(manager.running(), before);
        assert_eq!(control.sent(), ["bug-alice v1-bug started"]);

        control.set(&[]);
        *control.error.lock().unwrap() = None;
        manager.sync().await.unwrap();
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn shutdown_cuts_a_slow_check_short() {
    local(async {
        let env = dev_server().await;
        let api = fake_api(false).await;
        let control = FakeControl::default();
        let manager = manager(env.client(), &api, &control);
        // The check gets stuck reporting the new Worker to a slow API.
        control.slow_reports(Duration::from_secs(60));
        control.set(&[("bug-alice", BUG_VERSION)]);
        let (stop, stop_requested) = tokio::sync::oneshot::channel::<()>();
        let run = tokio::task::spawn_local(manager.run(stop_requested));
        tokio::time::sleep(Duration::from_millis(500)).await;

        let started = std::time::Instant::now();
        let _ = stop.send(());
        run.await.unwrap();

        assert!(
            started.elapsed() < Duration::from_secs(5),
            "stopping took {:?}",
            started.elapsed()
        );
        // The Worker whose "started" report was cut short is still stopped and
        // reported, so the Workers card doesn't show it as running.
        assert_eq!(control.sent(), ["bug-alice v1-bug stopped"]);
        env.shutdown().await.unwrap();
    })
    .await;
}
