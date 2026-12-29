//! Saves a Workflow's history for the replay tests in `tests/replay.rs`.
//!
//!     cargo run --example export_history -- <workflow-id> tests/histories/<name>.json
//!
//! The Rust SDK reads histories in its own JSON format, not the format of
//! `temporal workflow show --output json`, so export them with this instead.
//! It connects with TEMPORAL_ADDRESS (default localhost:7233).

use banking_worker::workflow::AccountTransferWorkflow;
use temporalio_client::{
    Client, ClientOptions, Connection, WorkflowFetchHistoryOptions, envconfig::LoadClientConfigProfileOptions,
};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let [workflow_id, path] = args.as_slice() else {
        return Err("usage: export_history <workflow-id> <file>".into());
    };

    let (mut connection_options, client_options) =
        ClientOptions::load_from_config(LoadClientConfigProfileOptions::builder().disable_file(true).build())?;
    connection_options.dns_load_balancing = None;
    let client = Client::new(Connection::connect(connection_options).await?, client_options)?;

    // The handle's type doesn't matter for reading history.
    let json = client
        .get_workflow_handle::<AccountTransferWorkflow>(workflow_id)
        .fetch_history(WorkflowFetchHistoryOptions::default())
        .to_json()
        .await?;
    std::fs::write(path, json)?;
    println!("Saved {workflow_id} to {path}");
    Ok(())
}
