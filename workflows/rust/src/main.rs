//! Runs the money transfer Workflows and Activities.

use std::sync::Arc;

use banking_worker::{
    activities::Activities,
    backend::BackendClient,
    bank::BankClient,
    bug_workers::BugWorkerManager,
    codec::EncryptionCodec,
    types::{STOP_TIMEOUT, TASK_QUEUE},
    workflow::AccountTransferWorkflow,
};
use temporalio_client::{
    Client, ClientOptions, Connection, envconfig::LoadClientConfigProfileOptions,
};
use temporalio_common::data_converters::{
    DataConverter, DefaultFailureConverter, PayloadConverter,
};
use temporalio_sdk::{Runtime, Worker, WorkerOptions};
use tokio::{sync::oneshot, task::LocalSet};

#[tokio::main]
async fn main() -> Result<(), Box<dyn std::error::Error>> {
    // A Worker's run loop isn't Send, so the Workers run on one LocalSet.
    LocalSet::new().run_until(run()).await
}

async fn run() -> Result<(), Box<dyn std::error::Error>> {
    let task_queue = env_or("TEMPORAL_TASK_QUEUE", TASK_QUEUE);
    let backend_url = env_or("BANKING_BACKEND_URL", "");

    // Environment only: a developer's default CLI profile may point at a real
    // Cloud namespace.
    let runtime = Arc::new(Runtime::from_current_tokio(Default::default())?);
    let (mut connection_options, mut client_options) = ClientOptions::load_from_config(
        LoadClientConfigProfileOptions::builder()
            .disable_file(true)
            .build(),
    )?;
    // On by default, this balances across every address a hostname resolves to
    // and doesn't fall back. Docker's host-gateway entry for host.docker.internal
    // includes an IPv6 address that can be unreachable, which fails the connection.
    connection_options.dns_load_balancing = None;

    if EncryptionCodec::enabled() {
        println!("Encrypting payloads");
        client_options.data_converter = DataConverter::new(
            PayloadConverter::default(),
            DefaultFailureConverter::default(),
            EncryptionCodec::new(),
        );
    }

    let connection = Connection::connect(connection_options).await?;
    let client = Client::new(connection, client_options)?;

    let backend = BackendClient::new(&backend_url)?;
    let activities = Activities {
        backend: backend.clone(),
        bank: BankClient::new(&backend_url)?,
    };

    // The main Worker runs every scenario but Bug in Workflow, on the shared queue.
    let worker_options = WorkerOptions::new(task_queue.as_str())
        .register_workflow::<AccountTransferWorkflow>()?
        .register_activities(activities.clone())
        .graceful_shutdown_period(STOP_TIMEOUT)
        .build();
    let worker = Worker::new(&runtime, client.clone(), worker_options)?;
    let (stop_main, main_stop_requested) = oneshot::channel::<()>();
    let mut main_worker = tokio::task::spawn_local(worker.run_until(main_stop_requested));
    println!("Rust worker started, listening on task queue: {task_queue}");

    // Bug in Workflow runs on each browser's own queue, with its own Worker.
    let (stop_bugs, bugs_stop_requested) = oneshot::channel::<()>();
    let manager = BugWorkerManager::new(runtime.clone(), client, activities, backend);
    let bug_workers = tokio::task::spawn_local(manager.run(bugs_stop_requested));

    // On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and
    // give in-flight Activities up to STOP_TIMEOUT to finish. Every Worker stops
    // at the same time.
    let ended_early = tokio::select! {
        () = shutdown_requested() => {
            println!("Shutting down; press Ctrl-C again to quit at once");
            tokio::spawn(async {
                shutdown_requested().await;
                std::process::exit(130);
            });
            None
        }
        result = &mut main_worker => Some(result),
    };
    let _ = stop_main.send(());
    let _ = stop_bugs.send(());
    let main_stopped = async {
        match ended_early {
            Some(result) => result,
            None => main_worker.await,
        }
    };
    let (main_result, _) = tokio::join!(main_stopped, bug_workers);
    main_result??;
    Ok(())
}

/// Resolves on SIGTERM or Ctrl-C.
async fn shutdown_requested() {
    let mut terminate = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())
        .expect("can listen for SIGTERM");
    tokio::select! {
        _ = tokio::signal::ctrl_c() => {}
        _ = terminate.recv() => {}
    }
}

fn env_or(name: &str, default: &str) -> String {
    std::env::var(name)
        .ok()
        .filter(|value| !value.is_empty())
        .unwrap_or_else(|| default.to_string())
}
