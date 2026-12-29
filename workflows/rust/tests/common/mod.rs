//! Helpers the test files share.

#![allow(dead_code)]

use std::{
    sync::{Arc, Mutex},
    time::Duration,
};

use banking_worker::types::{BankConfirmation, BankRequest, TransferInput, TransferResult};
use temporalio_macros::activities;
use temporalio_sdk::{
    ApplicationFailure, Runtime,
    activities::{ActivityContext, ActivityError},
    testing::{DevServerLogLevel, EphemeralExe, LocalServer, LocalWorkflowEnvironmentOptions, WorkflowEnvironment},
};
use wiremock::{Mock, MockServer, ResponseTemplate, matchers::method};

pub fn small() -> TransferInput {
    TransferInput { amount: 100.0, from_account: "ACC-001".to_string(), to_account: "ACC-002".to_string() }
}

pub fn large() -> TransferInput {
    TransferInput { amount: 1_500.0, ..small() }
}

/// Starts a Temporal dev server for one test, with the Step Search Attribute
/// the Workflow sets. The Rust SDK has no time-skipping test server, so timers
/// run in real time. Set TEMPORAL_CLI_PATH to use an installed `temporal`;
/// otherwise the SDK downloads one.
pub async fn dev_server() -> WorkflowEnvironment<LocalServer> {
    let executable = match std::env::var("TEMPORAL_CLI_PATH") {
        Ok(path) if !path.is_empty() => EphemeralExe::ExistingPath(path),
        _ => EphemeralExe::default(),
    };
    let options = LocalWorkflowEnvironmentOptions::builder()
        .server_executable(executable)
        .extra_args(vec!["--search-attribute".to_string(), "Step=Keyword".to_string()])
        .startup_timeout(Duration::from_secs(30))
        .log_level(DevServerLogLevel::Error)
        .build();
    WorkflowEnvironment::start_local(options).await.expect("the dev server starts")
}

pub fn runtime() -> Runtime {
    Runtime::from_current_tokio(Default::default()).expect("the runtime starts")
}

/// Stands in for the Activities: it records which ran, in order, what the
/// undo was given, and the idempotency keys.
#[derive(Clone, Default)]
pub struct FakeActivities {
    pub state: Arc<Mutex<FakeState>>,
    pub deposit_fails: bool,
    /// How long the deposit takes, to leave time to cancel it.
    pub deposit_takes: Duration,
}

#[derive(Default)]
pub struct FakeState {
    pub calls: Vec<String>,
    pub undone: String,
    pub keys: Vec<String>,
}

impl FakeActivities {
    pub fn ran(&self) -> Vec<String> {
        self.state.lock().unwrap().calls.clone()
    }

    fn record(&self, name: &str) {
        self.state.lock().unwrap().calls.push(name.to_string());
    }
}

#[activities]
impl FakeActivities {
    #[activity(name = "Validate")]
    pub async fn validate(self: Arc<Self>, _ctx: ActivityContext, _input: TransferInput) -> Result<(), ActivityError> {
        self.record("validate");
        Ok(())
    }

    #[activity(name = "Withdraw")]
    pub async fn withdraw(
        self: Arc<Self>,
        _ctx: ActivityContext,
        request: BankRequest,
    ) -> Result<BankConfirmation, ActivityError> {
        self.record("withdraw");
        self.state.lock().unwrap().keys.push(request.idempotency_key);
        Ok(BankConfirmation { confirmation_id: "CONF-W".to_string() })
    }

    #[activity(name = "Deposit")]
    pub async fn deposit(
        self: Arc<Self>,
        _ctx: ActivityContext,
        request: BankRequest,
    ) -> Result<BankConfirmation, ActivityError> {
        self.record("deposit");
        self.state.lock().unwrap().keys.push(request.idempotency_key);
        tokio::time::sleep(self.deposit_takes).await;
        if self.deposit_fails {
            return Err(ActivityError::application(
                ApplicationFailure::builder("Account is invalid")
                    .type_name("BankRejected".to_string())
                    .non_retryable(true)
                    .build(),
            ));
        }
        Ok(BankConfirmation { confirmation_id: "CONF-D".to_string() })
    }

    #[activity(name = "UndoWithdraw")]
    pub async fn undo_withdraw(
        self: Arc<Self>,
        _ctx: ActivityContext,
        withdrawal: BankConfirmation,
    ) -> Result<BankConfirmation, ActivityError> {
        self.record("undoWithdraw");
        self.state.lock().unwrap().undone = withdrawal.confirmation_id;
        Ok(BankConfirmation { confirmation_id: "CONF-U".to_string() })
    }

    #[activity(name = "SendNotification")]
    pub async fn send_notification(
        self: Arc<Self>,
        _ctx: ActivityContext,
        _result: TransferResult,
    ) -> Result<(), ActivityError> {
        self.record("sendNotification");
        Ok(())
    }

    #[activity(name = "RegisterApproval")]
    pub async fn register_approval(
        self: Arc<Self>,
        _ctx: ActivityContext,
        _input: TransferInput,
    ) -> Result<(), ActivityError> {
        self.record("registerApproval");
        Ok(())
    }

    #[activity(name = "RemoveApproval")]
    pub async fn remove_approval(self: Arc<Self>, _ctx: ActivityContext) -> Result<(), ActivityError> {
        self.record("removeApproval");
        Ok(())
    }
}

/// A stand-in for the app's server: it plays the bank, failing deposits with
/// 422 when `deposit_fails` is set, and answers every other call with 200. It
/// keeps every request.
pub async fn fake_api(deposit_fails: bool) -> MockServer {
    let server = MockServer::start().await;
    if deposit_fails {
        Mock::given(wiremock::matchers::path_regex("^/api/internal/bank/deposit/"))
            .respond_with(ResponseTemplate::new(422).set_body_string(r#"{"detail":"Account is invalid"}"#))
            .with_priority(1)
            .mount(&server)
            .await;
    }
    Mock::given(wiremock::matchers::path_regex("^/api/internal/bank/"))
        .respond_with(ResponseTemplate::new(200).set_body_string(r#"{"status":"ok","confirmation_id":"CONF-1"}"#))
        .with_priority(2)
        .mount(&server)
        .await;
    Mock::given(method("GET"))
        .respond_with(ResponseTemplate::new(200).set_body_string("[]"))
        .with_priority(3)
        .mount(&server)
        .await;
    Mock::given(wiremock::matchers::any())
        .respond_with(ResponseTemplate::new(200).set_body_string(r#"{"ok":true}"#))
        .with_priority(4)
        .mount(&server)
        .await;
    server
}
