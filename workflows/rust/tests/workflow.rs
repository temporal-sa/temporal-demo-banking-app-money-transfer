//! The transfer Workflow and the Bug in Workflow versions, run on a Temporal
//! dev server with stand-in Activities.

mod common;

use std::{future::Future, time::Duration};

use banking_worker::{
    activities::Activities,
    backend::{BackendClient, Event},
    bank::BankClient,
    bug_workflow::{
        AccountTransferWorkflowRecoverableFailure, AccountTransferWorkflowRecoverableFailureFixed,
    },
    types::{TransferInput, TransferResult},
    workflow::AccountTransferWorkflow,
};
use common::{FakeActivities, dev_server, fake_api, large, runtime, small};
use temporalio_client::{
    Client, WorkflowCancelOptions, WorkflowDescribeOptions, WorkflowExecutionStatus,
    WorkflowFetchHistoryOptions, WorkflowGetResultOptions, WorkflowHandle, WorkflowSignalOptions,
    WorkflowStartOptions, errors::WorkflowGetResultError,
};
use temporalio_common::{error::IncomingError, protos::temporal::api::enums::v1::EventType};
use temporalio_sdk::{Runtime, Worker, WorkerOptions, WorkerRunError};
use tokio::{sync::oneshot, task::JoinHandle};

/// Worker run loops aren't Send, so each test runs on a LocalSet.
async fn local<F: Future>(test: F) -> F::Output {
    tokio::task::LocalSet::new().run_until(test).await
}

/// A Worker running in the background until `stop` is sent.
struct RunningWorker {
    stop: oneshot::Sender<()>,
    done: JoinHandle<Result<(), WorkerRunError>>,
}

impl RunningWorker {
    fn start(runtime: &Runtime, client: &Client, options: WorkerOptions) -> Self {
        let worker = Worker::new(runtime, client.clone(), options).expect("the Worker starts");
        let (stop, stop_requested) = oneshot::channel();
        let done = tokio::task::spawn_local(worker.run_until(stop_requested));
        Self { stop, done }
    }

    async fn stop(self) {
        let _ = self.stop.send(());
        self.done.await.unwrap().expect("the Worker stops cleanly");
    }
}

fn transfer_worker(queue: &str, fake: &FakeActivities) -> WorkerOptions {
    WorkerOptions::new(queue)
        .register_workflow::<AccountTransferWorkflow>()
        .unwrap()
        .register_activities(fake.clone())
        .build()
}

async fn start_transfer(
    client: &Client,
    queue: &str,
    id: &str,
    input: TransferInput,
) -> WorkflowHandle<Client, AccountTransferWorkflow> {
    client
        .start_workflow(
            AccountTransferWorkflow::run,
            input,
            WorkflowStartOptions::new(queue, id).build(),
        )
        .await
        .expect("the transfer starts");
    client.get_workflow_handle::<AccountTransferWorkflow>(id)
}

/// The type and message of the Application Failure the Workflow failed with.
fn failure(result: Result<TransferResult, WorkflowGetResultError>) -> (String, String) {
    match result {
        Err(WorkflowGetResultError::Failed(error)) => match *error {
            IncomingError::Application(failure) => (
                failure.type_name().unwrap_or_default().to_string(),
                failure.to_string(),
            ),
            other => panic!("the Workflow failed with {other:?}, want an Application Failure"),
        },
        other => panic!("the Workflow ended with {other:?}, want a failure"),
    }
}

async fn history_has(client: &Client, id: &str, event_type: EventType) -> bool {
    client
        .get_workflow_handle::<AccountTransferWorkflow>(id)
        .fetch_history(WorkflowFetchHistoryOptions::default())
        .into_events()
        .await
        .unwrap()
        .iter()
        .any(|event| event.event_type() == event_type)
}

async fn wait_for(client: &Client, id: &str, event_type: EventType) {
    for _ in 0..100 {
        if history_has(client, id, event_type).await {
            return;
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    panic!("{id} never reached {event_type:?}");
}

#[tokio::test]
async fn a_transfer_runs_each_step_in_order() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-order", small()).await;
        let result = handle.get_result(WorkflowGetResultOptions::default()).await;

        assert_eq!(
            result.expect("the transfer succeeds"),
            TransferResult {
                withdrawal_id: "CONF-W".to_string(),
                deposit_id: "CONF-D".to_string(),
            }
        );
        assert_eq!(
            fake.ran(),
            ["validate", "withdraw", "deposit", "sendNotification"]
        );
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_large_transfer_waits_for_approval_before_it_withdraws() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-approved", large()).await;
        tokio::time::sleep(Duration::from_secs(3)).await;
        assert_eq!(
            fake.ran(),
            ["validate", "registerApproval"],
            "while waiting"
        );
        handle
            .signal(
                AccountTransferWorkflow::approve_transfer,
                (),
                WorkflowSignalOptions::default(),
            )
            .await
            .unwrap();
        let result = handle.get_result(WorkflowGetResultOptions::default()).await;

        result.expect("the approved transfer succeeds");
        assert_eq!(
            fake.ran(),
            [
                "validate",
                "registerApproval",
                "withdraw",
                "deposit",
                "sendNotification"
            ]
        );
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn an_approval_timeout_fails_the_transfer_before_any_money_moves() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        // No time skipping in the Rust SDK: this waits the full 30 seconds.
        let handle = start_transfer(env.client(), "q", "transfer-timeout", large()).await;
        let (failure_type, message) =
            failure(handle.get_result(WorkflowGetResultOptions::default()).await);

        assert_eq!(failure_type, "ApprovalTimeout");
        assert_eq!(message, "Approval not received within 30 seconds");
        assert_eq!(
            fake.ran(),
            ["validate", "registerApproval", "removeApproval"]
        );
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_denied_transfer_fails_at_once_before_any_money_moves() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-denied", large()).await;
        wait_for(env.client(), "transfer-denied", EventType::TimerStarted).await;
        handle
            .signal(
                AccountTransferWorkflow::deny_transfer,
                (),
                WorkflowSignalOptions::default(),
            )
            .await
            .unwrap();
        let (failure_type, _) =
            failure(handle.get_result(WorkflowGetResultOptions::default()).await);

        assert_eq!(failure_type, "ApprovalDenied");
        // No removeApproval call: the transfer ended on the denial, not on the timeout.
        assert_eq!(fake.ran(), ["validate", "registerApproval"]);
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn a_failed_deposit_undoes_the_withdrawal() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities {
            deposit_fails: true,
            ..Default::default()
        };
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-rejected", small()).await;
        let (failure_type, message) =
            failure(handle.get_result(WorkflowGetResultOptions::default()).await);

        assert_eq!(
            (failure_type.as_str(), message.as_str()),
            ("DepositFailed", "Account is invalid")
        );
        assert_eq!(
            fake.ran(),
            ["validate", "withdraw", "deposit", "undoWithdraw"]
        );
        assert_eq!(
            fake.state.lock().unwrap().undone,
            "CONF-W",
            "the undo gets the withdrawal's ID"
        );
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn cancelling_during_the_deposit_cancels_the_transfer_without_the_undo() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities {
            deposit_fails: true,
            deposit_takes: Duration::from_secs(3),
            ..Default::default()
        };
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-cancelled", small()).await;
        wait_for(
            env.client(),
            "transfer-cancelled",
            EventType::ActivityTaskStarted,
        )
        .await;
        while !fake.ran().contains(&"deposit".to_string()) {
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        handle
            .cancel(WorkflowCancelOptions::default())
            .await
            .unwrap();
        let result = handle.get_result(WorkflowGetResultOptions::default()).await;

        assert!(
            matches!(result, Err(WorkflowGetResultError::Cancelled { .. })),
            "the transfer ended with {result:?}, want Canceled"
        );
        // Let the deposit's attempt finish: its failure must not start the undo.
        tokio::time::sleep(Duration::from_secs(4)).await;
        assert_eq!(fake.ran(), ["validate", "withdraw", "deposit"]);
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn cancelling_during_the_approval_wait_cancels_the_transfer() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-cancel-wait", large()).await;
        wait_for(
            env.client(),
            "transfer-cancel-wait",
            EventType::TimerStarted,
        )
        .await;
        handle
            .cancel(WorkflowCancelOptions::default())
            .await
            .unwrap();
        let result = handle.get_result(WorkflowGetResultOptions::default()).await;

        assert!(
            matches!(result, Err(WorkflowGetResultError::Cancelled { .. })),
            "the transfer ended with {result:?}, want Canceled"
        );
        // No ApprovalTimeout path: the approval isn't removed and no money moves.
        assert_eq!(fake.ran(), ["validate", "registerApproval"]);
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn the_idempotency_key_is_the_same_on_the_withdrawal_and_the_deposit() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let worker = RunningWorker::start(&runtime, env.client(), transfer_worker("q", &fake));

        let handle = start_transfer(env.client(), "q", "transfer-key", small()).await;
        handle
            .get_result(WorkflowGetResultOptions::default())
            .await
            .unwrap();

        let keys = fake.state.lock().unwrap().keys.clone();
        assert_eq!(keys.len(), 2, "keys = {keys:?}");
        assert!(!keys[0].is_empty() && keys[0] == keys[1], "keys = {keys:?}");
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}

#[tokio::test]
async fn every_callback_carries_the_workflow_id() {
    // Between them these cases run every Activity for real: a happy path, an
    // approval that times out, and a deposit that fails and is undone.
    let cases = [
        ("happy", small(), false),
        ("timeout", large(), false),
        ("rejected", small(), true),
    ];
    let runs = cases.map(|(name, input, deposit_fails)| async move {
        local(async move {
            let workflow_id = format!("transfer-7f3a-{name}");
            let api = fake_api(deposit_fails).await;
            let env = dev_server().await;
            let runtime = runtime();
            let activities = Activities {
                backend: BackendClient::new(&api.uri()).unwrap(),
                bank: BankClient::new(&api.uri()).unwrap(),
            };
            let options = WorkerOptions::new("q")
                .register_workflow::<AccountTransferWorkflow>()
                .unwrap()
                .register_activities(activities)
                .build();
            let worker = RunningWorker::start(&runtime, env.client(), options);

            let handle = start_transfer(env.client(), "q", &workflow_id, input).await;
            let _ = handle.get_result(WorkflowGetResultOptions::default()).await;
            worker.stop().await;
            env.shutdown().await.unwrap();

            let (mut events, mut approvals_added, mut approvals_removed, mut bank) = (0, 0, 0, 0);
            for request in api.received_requests().await.unwrap() {
                let path = request.url.path().to_string();
                if path == "/api/internal/events" {
                    events += 1;
                    let event: Event = serde_json::from_slice(&request.body).unwrap();
                    assert_eq!(
                        event.workflow_id, workflow_id,
                        "{}/{} event",
                        event.step, event.status
                    );
                } else if let Some(id) = path.strip_prefix("/api/internal/pending-approvals/") {
                    assert_eq!(id, workflow_id, "{} approval", request.method);
                    if request.method.as_str() == "POST" {
                        approvals_added += 1;
                    } else {
                        approvals_removed += 1;
                    }
                } else if path.starts_with("/api/internal/bank/") {
                    bank += 1;
                    assert!(
                        path.ends_with(&format!("/{workflow_id}")),
                        "bank call {path}"
                    );
                } else {
                    panic!("unexpected callback {} {path}", request.method);
                }
            }
            assert!(events > 0, "{name}: the Workflow sent no events");
            if name == "timeout" {
                assert_eq!((approvals_added, approvals_removed), (1, 1), "{name}");
            }
            if name == "rejected" {
                assert_eq!(
                    bank, 3,
                    "want a withdraw, a deposit and an undo at the bank"
                );
            }
        })
        .await
    });
    futures::future::join_all(runs).await;
}

#[tokio::test]
async fn the_bug_fails_the_workflow_task_and_the_fix_finishes_the_transfer() {
    local(async {
        let env = dev_server().await;
        let runtime = runtime();
        let fake = FakeActivities::default();
        let queue = "MoneyTransfer-bug-test";
        let v1 = WorkerOptions::new(queue)
            .register_workflow::<AccountTransferWorkflowRecoverableFailure>()
            .unwrap()
            .register_activities(fake.clone())
            .build();
        let worker = RunningWorker::start(&runtime, env.client(), v1);

        let handle = env
            .client()
            .start_workflow(
                AccountTransferWorkflowRecoverableFailure::run,
                small(),
                WorkflowStartOptions::new(queue, "transfer-bug").build(),
            )
            .await
            .unwrap();
        // A panic fails the Workflow Task, not the Workflow: the transfer stays Running.
        wait_for(env.client(), "transfer-bug", EventType::WorkflowTaskFailed).await;
        let status = handle
            .describe(WorkflowDescribeOptions::default())
            .await
            .unwrap()
            .status();
        assert_eq!(status, WorkflowExecutionStatus::Running);
        assert_eq!(fake.ran(), ["validate", "withdraw"]);
        worker.stop().await;

        // Version 2 on the same queue replays the history and carries on.
        let v2 = WorkerOptions::new(queue)
            .register_workflow::<AccountTransferWorkflowRecoverableFailureFixed>()
            .unwrap()
            .register_activities(fake.clone())
            .build();
        let worker = RunningWorker::start(&runtime, env.client(), v2);
        let result = handle.get_result(WorkflowGetResultOptions::default()).await;

        result.expect("the fixed transfer succeeds");
        assert_eq!(
            fake.ran(),
            ["validate", "withdraw", "deposit", "sendNotification"]
        );
        worker.stop().await;
        env.shutdown().await.unwrap();
    })
    .await;
}
