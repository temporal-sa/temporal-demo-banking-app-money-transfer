//! Calls to the app's server: step updates, approvals, and the Bug in
//! Workflow Worker list and reports.

use std::time::Duration;

use serde::{Deserialize, Serialize};
use serde_json::json;

use crate::types::TransferInput;

/// Bounds one call to the API, connection and body included. An Activity makes
/// up to two callbacks around about a second of work, so this keeps a slow API
/// well inside the Activities' 5 s StartToClose timeout. Timing out there would
/// retry the Activity and replay its UI events.
pub const CALLBACK_TIMEOUT: Duration = Duration::from_secs(1);

/// The most of a reply the Worker reads.
const MAX_REPLY_BYTES: usize = 1 << 20;

/// A step update for the browser.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct Event {
    pub workflow_id: String,
    pub step: String,
    pub status: String,
    pub attempt: u32,
    pub max_attempts: u32,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    pub detail: String,
    pub timestamp: String,
}

impl Event {
    pub fn new(step: &str, status: &str) -> Self {
        Self { step: step.to_string(), status: status.to_string(), ..Default::default() }
    }

    pub fn attempt(mut self, attempt: u32, max_attempts: u32) -> Self {
        self.attempt = attempt;
        self.max_attempts = max_attempts;
        self
    }

    pub fn error(mut self, error: impl Into<String>) -> Self {
        self.error = Some(error.into());
        self
    }

    pub fn detail(mut self, detail: impl Into<String>) -> Self {
        self.detail = detail.into();
        self
    }
}

/// One Bug in Workflow queue to run, as the API lists it.
#[derive(Clone, Debug, PartialEq, Eq, Deserialize)]
pub struct BugQueue {
    pub task_queue: String,
    pub version: String,
}

/// Pushes step updates, approvals and Bug in Workflow Worker reports to the
/// API, and asks it which Bug in Workflow queues to run. Every push is best
/// effort: a missed UI update shouldn't fail the Activity. One client, and so
/// one connection pool, for the process.
#[derive(Clone)]
pub struct BackendClient {
    base_url: String,
    http: reqwest::Client,
}

impl BackendClient {
    /// A client for the API. With no URL, calls do nothing.
    pub fn new(base_url: &str) -> reqwest::Result<Self> {
        Ok(Self {
            base_url: base_url.trim_end_matches('/').to_string(),
            http: reqwest::Client::builder().timeout(CALLBACK_TIMEOUT).pool_max_idle_per_host(64).build()?,
        })
    }

    /// Sends a step update.
    pub async fn emit(&self, workflow_id: &str, mut event: Event) {
        event.workflow_id = workflow_id.to_string();
        event.timestamp = chrono::Local::now().to_rfc3339_opts(chrono::SecondsFormat::Secs, false);
        if event.attempt == 0 {
            event.attempt = 1;
        }
        if event.max_attempts == 0 {
            event.max_attempts = 1;
        }
        self.send(reqwest::Method::POST, "/api/internal/events", Some(json!(event))).await;
    }

    /// Adds a pending approval.
    pub async fn register_approval(&self, workflow_id: &str, input: &TransferInput) {
        let body = json!({
            "from_account": input.from_account,
            "to_account": input.to_account,
            "amount": input.amount,
            "created_at": chrono::Local::now().to_rfc3339_opts(chrono::SecondsFormat::Secs, false),
        });
        let path = format!("/api/internal/pending-approvals/{workflow_id}");
        self.send(reqwest::Method::POST, &path, Some(body)).await;
    }

    /// Drops a pending approval.
    pub async fn remove_approval(&self, workflow_id: &str) {
        let path = format!("/api/internal/pending-approvals/{workflow_id}");
        self.send(reqwest::Method::DELETE, &path, None).await;
    }

    /// Lists the Bug in Workflow queues to run, and with which version of the
    /// code.
    pub async fn bug_queues(&self) -> Result<Vec<BugQueue>, String> {
        if self.base_url.is_empty() {
            return Ok(Vec::new());
        }
        let response = self
            .http
            .get(format!("{}/api/internal/bug-queues", self.base_url))
            .send()
            .await
            .map_err(|error| format!("GET /api/internal/bug-queues: {error}"))?;
        let status = response.status();
        let data = read_capped(response).await.map_err(|error| format!("GET /api/internal/bug-queues: {error}"))?;
        if status != reqwest::StatusCode::OK {
            return Err(format!("GET /api/internal/bug-queues: {}", status.as_u16()));
        }
        serde_json::from_slice(&data).map_err(|error| format!("GET /api/internal/bug-queues: {error}"))
    }

    /// Tells the API a Bug in Workflow Worker started or stopped, so the
    /// browser can show it.
    pub async fn report_worker(&self, task_queue: &str, identity: &str, version: &str, state: &str) {
        let body = json!({
            "task_queue": task_queue,
            "identity": identity,
            "version": version,
            "state": state,
        });
        self.send(reqwest::Method::POST, "/api/internal/bug-workers", Some(body)).await;
    }

    async fn send(&self, method: reqwest::Method, path: &str, body: Option<serde_json::Value>) {
        if self.base_url.is_empty() {
            return;
        }
        let mut request = self.http.request(method.clone(), format!("{}{path}", self.base_url));
        if let Some(body) = body {
            request = request.json(&body);
        }
        match request.send().await {
            Ok(response) => {
                let status = response.status();
                // Read to the end so the connection goes back to the pool.
                let _ = read_capped(response).await;
                if !status.is_success() {
                    eprintln!("API callback was rejected: {method} {path}: {}", status.as_u16());
                }
            }
            Err(error) => eprintln!("API callback failed: {method} {path}: {error}"),
        }
    }
}

/// Reads a reply's body, up to 1 MB.
pub(crate) async fn read_capped(mut response: reqwest::Response) -> reqwest::Result<Vec<u8>> {
    let mut data = Vec::new();
    while let Some(chunk) = response.chunk().await? {
        let room = MAX_REPLY_BYTES - data.len();
        data.extend_from_slice(&chunk[..chunk.len().min(room)]);
        if data.len() == MAX_REPLY_BYTES {
            break;
        }
    }
    Ok(data)
}
