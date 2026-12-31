//! Replays histories recorded from the Rust Worker running in Docker. A
//! replay fails if a code change would break transfers that are already
//! running. To record a new history, see `examples/export_history.rs`.

use banking_worker::{bug_workflow::AccountTransferWorkflowRecoverableFailureFixed, workflow::AccountTransferWorkflow};
use temporalio_client::WorkflowHistory;
use temporalio_sdk::workflow_replayer::{WorkflowReplayer, WorkflowReplayerOptions};

fn history(name: &str) -> WorkflowHistory {
    let path = format!("{}/tests/histories/{name}.json", env!("CARGO_MANIFEST_DIR"));
    let bytes = std::fs::read(&path).expect("the history file exists");
    WorkflowHistory::from_json(&bytes).expect("the history file is valid")
}

fn transfer_replayer() -> WorkflowReplayer {
    let options = WorkflowReplayerOptions::new().register_workflow::<AccountTransferWorkflow>().unwrap().build();
    WorkflowReplayer::new(options).unwrap()
}

async fn replay_transfer(name: &str) {
    if let Err(error) = transfer_replayer().replay_workflow(history(name)).await {
        panic!("{name}.json doesn't replay: {error}");
    }
}

#[tokio::test]
async fn happy_path_replays() {
    replay_transfer("happy").await;
}

#[tokio::test]
async fn api_downtime_replays() {
    replay_transfer("downtime").await;
}

#[tokio::test]
async fn invalid_account_replays() {
    replay_transfer("invalid").await;
}

#[tokio::test]
async fn approved_transfer_replays() {
    replay_transfer("approved").await;
}

#[tokio::test]
async fn approval_timeout_replays() {
    replay_transfer("timeout").await;
}

#[tokio::test]
async fn fixed_bug_workflow_replays_the_stuck_history() {
    let options = WorkflowReplayerOptions::new()
        .register_workflow::<AccountTransferWorkflowRecoverableFailureFixed>()
        .unwrap()
        .build();
    let replayer = WorkflowReplayer::new(options).unwrap();
    if let Err(error) = replayer.replay_workflow(history("bug-stuck")).await {
        panic!("the fixed Workflow doesn't replay bug-stuck.json: {error}");
    }
}
