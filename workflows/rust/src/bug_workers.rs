//! The Bug in Workflow scenario's Workers: one per browser, each on that
//! browser's own Task Queue, so "Deploy code fix" in one browser changes only
//! that browser's Worker.
//!
//! Every couple of seconds the manager asks the API which queues to run and
//! with which version of the code. For a new queue it starts a Worker. When a
//! queue's version changes, it stops the old Worker before it starts the new
//! one, so the two versions never poll the same queue at once. When a queue
//! drops off the list, it stops its Worker. The main Worker, on the shared
//! queue, isn't touched.

use std::{cell::Cell, collections::HashMap, future::Future, rc::Rc, sync::Arc, time::Duration};

use temporalio_client::Client;
use temporalio_sdk::{
    Runtime, Worker, WorkerOptions,
    runtime::{
        PollerBehavior,
        worker_tuner::{FixedSizeSlotSupplier, TunerHolder},
    },
};
use tokio::{
    sync::{mpsc, oneshot},
    task::JoinHandle,
};

use crate::{
    activities::Activities,
    backend::{BackendClient, BugQueue},
    bug_workflow::{
        AccountTransferWorkflowRecoverableFailure, AccountTransferWorkflowRecoverableFailureFixed,
    },
    types::STOP_TIMEOUT,
};

/// The Bug in Workflow code versions: v1 has the bug, v2 has the fix.
pub const BUG_VERSION: &str = "v1";
pub const FIXED_VERSION: &str = "v2";

/// How often the manager asks the API which queues to run.
const SYNC_INTERVAL: Duration = Duration::from_secs(2);

/// The API, as the manager uses it.
pub trait BugControl {
    fn bug_queues(&self) -> impl Future<Output = Result<Vec<BugQueue>, String>>;
    fn report_worker(
        &self,
        task_queue: &str,
        identity: &str,
        version: &str,
        state: &str,
    ) -> impl Future<Output = ()>;
}

impl BugControl for BackendClient {
    async fn bug_queues(&self) -> Result<Vec<BugQueue>, String> {
        BackendClient::bug_queues(self).await
    }

    async fn report_worker(&self, task_queue: &str, identity: &str, version: &str, state: &str) {
        BackendClient::report_worker(self, task_queue, identity, version, state).await;
    }
}

/// One running bug Worker.
struct BugWorker {
    /// Tells a crash apart from a stop the manager asked for.
    id: u64,
    version: String,
    identity: String,
    stopping: Rc<Cell<bool>>,
    /// Taken when the manager asks the Worker to stop.
    stop: Option<oneshot::Sender<()>>,
    done: JoinHandle<()>,
    /// Shuts the Worker down without the manager knowing, for tests.
    #[cfg(any(test, feature = "testing"))]
    shut_down: Box<dyn Fn()>,
}

impl BugWorker {
    /// Asks the Worker to stop, so its end isn't taken for a crash.
    fn request_stop(&mut self) {
        self.stopping.set(true);
        if let Some(stop) = self.stop.take() {
            let _ = stop.send(());
        }
    }
}

/// A bug Worker that stopped on its own.
struct Crash {
    task_queue: String,
    id: u64,
    error: String,
}

/// Runs the Bug in Workflow Workers. It lives on a Tokio `LocalSet`, because a
/// Worker's run loop isn't `Send`. The map of running Workers is owned by the
/// manager and changed only through `&mut self`; a Worker that crashes tells
/// the manager through a channel instead of touching the map.
pub struct BugWorkerManager<C> {
    runtime: Arc<Runtime>,
    client: Client,
    activities: Activities,
    control: C,
    running: HashMap<String, BugWorker>,
    next_id: u64,
    crashes: mpsc::UnboundedSender<Crash>,
    crashed: mpsc::UnboundedReceiver<Crash>,
}

impl<C: BugControl> BugWorkerManager<C> {
    /// A manager whose Workers use this client and these Activities.
    pub fn new(runtime: Arc<Runtime>, client: Client, activities: Activities, control: C) -> Self {
        let (crashes, crashed) = mpsc::unbounded_channel();
        Self {
            runtime,
            client,
            activities,
            control,
            running: HashMap::new(),
            next_id: 0,
            crashes,
            crashed,
        }
    }

    /// Checks the API every two seconds until `shutdown` completes, then stops
    /// every Worker it started, all at once. Shutdown cuts a check short, so a
    /// stop during a version swap doesn't wait for the swap first.
    pub async fn run(mut self, shutdown: impl Future) {
        tokio::pin!(shutdown);
        let mut ticker = tokio::time::interval(SYNC_INTERVAL);
        ticker.set_missed_tick_behavior(tokio::time::MissedTickBehavior::Delay);
        loop {
            tokio::select! {
                _ = &mut shutdown => break,
                _ = ticker.tick() => {
                    let checked = tokio::select! {
                        result = self.sync() => Some(result),
                        _ = &mut shutdown => None,
                    };
                    match checked {
                        None => break,
                        // The API may be restarting; the next check tries again.
                        Some(Err(error)) => {
                            eprintln!("Bug in Workflow Workers: couldn't check the API: {error}");
                        }
                        Some(Ok(())) => {}
                    }
                }
                Some(crash) = self.crashed.recv() => self.on_crash(crash).await,
            }
        }
        self.stop_all().await;
    }

    /// Makes one check: starts, swaps and stops Workers to match the API's
    /// list.
    pub async fn sync(&mut self) -> Result<(), String> {
        // Handle Workers that crashed since the last check first.
        while let Ok(crash) = self.crashed.try_recv() {
            self.on_crash(crash).await;
        }
        let wanted: HashMap<String, String> = self
            .control
            .bug_queues()
            .await?
            .into_iter()
            .map(|queue| (queue.task_queue, queue.version))
            .collect();

        let outdated: Vec<String> = self
            .running
            .iter()
            .filter(|(queue, worker)| wanted.get(*queue) != Some(&worker.version))
            .map(|(queue, _)| queue.clone())
            .collect();
        for queue in outdated {
            self.stop(&queue).await;
        }
        for (queue, version) in wanted {
            if self.running.contains_key(&queue) {
                continue;
            }
            if let Err(error) = self.start(&queue, &version).await {
                eprintln!("Bug in Workflow: couldn't start a Worker on {queue}: {error}");
            }
        }
        Ok(())
    }

    /// The queues with a Worker now, and each one's version.
    pub fn running(&self) -> HashMap<String, String> {
        self.running
            .iter()
            .map(|(queue, worker)| (queue.clone(), worker.version.clone()))
            .collect()
    }

    async fn start(&mut self, queue: &str, version: &str) -> Result<(), String> {
        let fixed = version == FIXED_VERSION;
        let identity = format!(
            "{}{}",
            if fixed { "v2-fixed@" } else { "v1-bug@" },
            process_name()
        );
        // Few slots and pollers: one browser's transfers need little, and each of
        // these Workers holds open long polls to Temporal, up to
        // BANKING_MAX_BUG_WORKERS of them per process.
        let tuner = TunerHolder::builder()
            .workflow_task_slot_supplier(FixedSizeSlotSupplier::new(2))
            .activity_task_slot_supplier(FixedSizeSlotSupplier::new(5))
            .local_activity_task_slot_supplier(FixedSizeSlotSupplier::new(1))
            .nexus_task_slot_supplier(FixedSizeSlotSupplier::new(1))
            .build();
        let options = WorkerOptions::new(queue)
            .client_identity_override(identity.clone())
            .tuner(tuner)
            .workflow_task_poller_behavior(PollerBehavior::SimpleMaximum(2))
            .activity_task_poller_behavior(PollerBehavior::SimpleMaximum(1))
            .graceful_shutdown_period(STOP_TIMEOUT)
            .register_activities(self.activities.clone());
        let options = if fixed {
            options.register_workflow::<AccountTransferWorkflowRecoverableFailureFixed>()
        } else {
            options.register_workflow::<AccountTransferWorkflowRecoverableFailure>()
        }
        .map_err(|error| error.to_string())?
        .build();
        let worker = Worker::new(&self.runtime, self.client.clone(), options)
            .map_err(|error| error.to_string())?;

        self.next_id += 1;
        let id = self.next_id;
        #[cfg(any(test, feature = "testing"))]
        let shut_down = Box::new(worker.shutdown_handle());
        let stopping = Rc::new(Cell::new(false));
        let (stop, stop_requested) = oneshot::channel();
        let done = tokio::task::spawn_local({
            let (stopping, crashes, queue) =
                (stopping.clone(), self.crashes.clone(), queue.to_string());
            async move {
                let result = worker.run_until(stop_requested).await;
                if !stopping.get() {
                    let error = match result {
                        Ok(()) => "the Worker stopped".to_string(),
                        Err(error) => error.to_string(),
                    };
                    let _ = crashes.send(Crash {
                        task_queue: queue,
                        id,
                        error,
                    });
                } else if let Err(error) = result {
                    eprintln!(
                        "Bug in Workflow: the Worker on {queue} stopped with an error: {error}"
                    );
                }
            }
        });
        self.running.insert(
            queue.to_string(),
            BugWorker {
                id,
                version: version.to_string(),
                identity: identity.clone(),
                stopping,
                stop: Some(stop),
                done,
                #[cfg(any(test, feature = "testing"))]
                shut_down,
            },
        );

        // The Worker is in the map before this report, so if shutdown cuts the
        // report short, stop_all still stops it and reports it stopped. Every
        // report comes from the manager in turn, so "started" still comes
        // before that Worker's "stopped".
        self.control
            .report_worker(queue, &identity, version, "started")
            .await;
        println!("Bug in Workflow: started a Worker {identity} on {queue}");
        Ok(())
    }

    /// Makes the queue's Worker stop as if it had crashed: the manager didn't
    /// ask for it. For tests.
    #[cfg(any(test, feature = "testing"))]
    pub fn crash_for_test(&self, queue: &str) {
        if let Some(worker) = self.running.get(queue) {
            (worker.shut_down)();
        }
    }

    async fn on_crash(&mut self, crash: Crash) {
        // The queue may already run a newer Worker.
        if self.running.get(&crash.task_queue).map(|worker| worker.id) != Some(crash.id) {
            return;
        }
        let worker = self
            .running
            .remove(&crash.task_queue)
            .expect("checked above");
        eprintln!(
            "Bug in Workflow: the Worker {} on {} crashed: {}",
            worker.identity, crash.task_queue, crash.error
        );
        self.control
            .report_worker(
                &crash.task_queue,
                &worker.identity,
                &worker.version,
                "stopped",
            )
            .await;
    }

    /// Stops the queue's Worker. The Worker stays in the map until it has
    /// stopped, so if shutdown cuts this short, `stop_all` still waits for it.
    async fn stop(&mut self, queue: &str) {
        let Some(worker) = self.running.get_mut(queue) else {
            return;
        };
        worker.request_stop();
        let _ = (&mut worker.done).await;
        let worker = self.running.remove(queue).expect("still in the map");
        Self::report_stopped(&self.control, queue, &worker).await;
    }

    /// Stops every Worker at the same time, so shutdown fits in a container's
    /// grace period.
    async fn stop_all(&mut self) {
        let workers: Vec<_> = self.running.drain().collect();
        let control = &self.control;
        futures::future::join_all(
            workers
                .into_iter()
                .map(|(queue, worker)| Self::stop_worker(control, queue, worker)),
        )
        .await;
    }

    async fn stop_worker(control: &C, queue: String, mut worker: BugWorker) {
        worker.request_stop();
        let _ = (&mut worker.done).await;
        Self::report_stopped(control, &queue, &worker).await;
    }

    async fn report_stopped(control: &C, queue: &str, worker: &BugWorker) {
        control
            .report_worker(queue, &worker.identity, &worker.version, "stopped")
            .await;
        println!(
            "Bug in Workflow: stopped a Worker {} on {queue}",
            worker.identity
        );
    }
}

/// pid@host, as the SDK's own default Worker identity has it.
fn process_name() -> String {
    format!(
        "{}@{}",
        std::process::id(),
        gethostname::gethostname().to_string_lossy()
    )
}
