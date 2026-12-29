//! The Activities and their HTTP clients, against a stand-in for the app's
//! server.

mod common;

use std::time::{Duration, Instant};

use banking_worker::{
    activities::Activities,
    backend::{BackendClient, BugQueue, Event},
    bank::BankClient,
    types::{BankConfirmation, BankRequest},
};
use common::small;
use serde_json::Value;
use temporalio_sdk::{
    ApplicationFailure,
    activities::ActivityError,
    testing::{ActivityEnvironment, ActivityEnvironmentError},
};
use wiremock::{
    Mock, MockServer, ResponseTemplate,
    matchers::{any, path, path_regex},
};

const ACTIVITY_TIMEOUT: Duration = Duration::from_secs(5);
/// Longer than any test waits.
const HUNG: Duration = Duration::from_secs(30);

fn deposit() -> BankRequest {
    BankRequest { account: "ACC-002".to_string(), amount: 100.0, idempotency_key: "key-1".to_string() }
}

/// A bank that answers every bank call with `status` and `body`, and every
/// other call with 200.
async fn bank_replying(status: u16, body: &str) -> MockServer {
    let server = MockServer::start().await;
    Mock::given(path_regex("^/api/internal/bank/"))
        .respond_with(ResponseTemplate::new(status).set_body_string(body))
        .with_priority(1)
        .mount(&server)
        .await;
    Mock::given(any())
        .respond_with(ResponseTemplate::new(200).set_body_string(r#"{"ok":true}"#))
        .with_priority(2)
        .mount(&server)
        .await;
    server
}

fn activities_for(server: &MockServer) -> Activities {
    Activities { backend: BackendClient::new(&server.uri()).unwrap(), bank: BankClient::new(&server.uri()).unwrap() }
}

fn environment(activities: Activities) -> ActivityEnvironment {
    ActivityEnvironment::builder_with_default().register_activities(activities).build()
}

/// The bank call's path and JSON body.
async fn bank_call(server: &MockServer) -> (String, Value) {
    let request = server
        .received_requests()
        .await
        .unwrap()
        .into_iter()
        .find(|request| request.url.path().starts_with("/api/internal/bank/"))
        .expect("a call to the bank");
    (request.url.path().to_string(), serde_json::from_slice(&request.body).unwrap())
}

/// The Application Failure an Activity failed with.
fn bank_failure<T: std::fmt::Debug>(result: Result<T, ActivityEnvironmentError>) -> Box<ApplicationFailure> {
    match result {
        Err(ActivityEnvironmentError::Activity(ActivityError::Application(failure))) => failure,
        other => panic!("the Activity returned {other:?}, want an Application Failure"),
    }
}

#[tokio::test]
async fn a_deposit_returns_the_banks_confirmation_id() {
    let server = bank_replying(200, r#"{"status":"ok","confirmation_id":"CONF-D"}"#).await;

    let result = environment(activities_for(&server)).run(Activities::deposit, deposit()).await.unwrap();

    assert_eq!(result.confirmation_id, "CONF-D");
    let (path, sent) = bank_call(&server).await;
    assert_eq!(path, "/api/internal/bank/deposit/test");
    assert_eq!(sent["idempotency_key"], "key-1");
    assert_eq!(sent["account"], "ACC-002");
    assert_eq!(sent["attempt"], 1);
}

#[tokio::test]
async fn an_undo_sends_the_withdrawals_confirmation_id() {
    let server = bank_replying(200, r#"{"status":"ok","confirmation_id":"CONF-U"}"#).await;

    let withdrawal = BankConfirmation { confirmation_id: "CONF-W".to_string() };
    environment(activities_for(&server)).run(Activities::undo_withdraw, withdrawal).await.unwrap();

    let (path, sent) = bank_call(&server).await;
    assert!(path.starts_with("/api/internal/bank/undo-withdraw/"), "called {path}");
    assert_eq!(sent["withdrawal_id"], "CONF-W");
    assert_eq!(sent["idempotency_key"], "CONF-W", "the withdrawal's ID is the key");
}

#[tokio::test]
async fn a_bank_outage_is_retried() {
    let server = bank_replying(503, r#"{"detail":"Bank API unavailable"}"#).await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::deposit, deposit()).await);

    assert!(!failure.is_non_retryable());
    assert_eq!(failure.type_name(), Some("BankUnavailable"));
    assert_eq!(failure.to_string(), "Bank API unavailable");
}

#[tokio::test]
async fn an_invalid_account_isnt_retried() {
    let server = bank_replying(422, r#"{"detail":"Account is invalid"}"#).await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::deposit, deposit()).await);

    assert!(failure.is_non_retryable());
    assert_eq!(failure.type_name(), Some("BankRejected"));
    assert_eq!(failure.to_string(), "Account is invalid");
}

#[tokio::test]
async fn a_reply_that_isnt_json_still_fails_by_its_status() {
    let server = bank_replying(502, "<html>Bad Gateway</html>").await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(!failure.is_non_retryable());
    assert_eq!(failure.to_string(), "The bank refused the withdraw");
}

#[tokio::test]
async fn a_rate_limit_is_retried() {
    let server = bank_replying(429, r#"{"detail":"Slow down"}"#).await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(!failure.is_non_retryable(), "a 429 failed the withdrawal for good");
}

#[tokio::test]
async fn a_request_timeout_is_retried() {
    let server = bank_replying(408, r#"{"detail":"Too slow"}"#).await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(!failure.is_non_retryable(), "a 408 failed the withdrawal for good");
}

#[tokio::test]
async fn a_success_without_a_confirmation_id_is_retried() {
    let server = bank_replying(200, r#"{"status":"ok"}"#).await;

    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(!failure.is_non_retryable());
    assert_eq!(failure.to_string(), "The bank's reply had no confirmation ID");
}

#[tokio::test]
async fn a_failed_callback_doesnt_fail_the_activity() {
    let server = MockServer::start().await;
    Mock::given(any())
        .respond_with(ResponseTemplate::new(503).set_body_string(r#"{"detail":"Unknown session"}"#))
        .mount(&server)
        .await;

    environment(activities_for(&server))
        .run(Activities::register_approval, small())
        .await
        .expect("RegisterApproval succeeds on a 503 from the API");

    let paths: Vec<String> =
        server.received_requests().await.unwrap().iter().map(|request| request.url.path().to_string()).collect();
    assert_eq!(paths, ["/api/internal/events", "/api/internal/pending-approvals/test"]);
}

#[tokio::test]
async fn a_hung_api_doesnt_time_out_the_activity() {
    let server = MockServer::start().await;
    Mock::given(any()).respond_with(ResponseTemplate::new(200).set_delay(HUNG)).mount(&server).await;
    let backend = BackendClient::new(&server.uri()).unwrap();

    let start = Instant::now();
    backend.emit("transfer-1", Event::new("validate", "running")).await;
    assert!(start.elapsed() < Duration::from_secs(2), "a callback to a hung API took {:?}", start.elapsed());

    // Validate makes two callbacks around a second of work, and must still
    // finish inside its StartToClose timeout so a retry doesn't replay its UI
    // events.
    let start = Instant::now();
    environment(activities_for(&server))
        .run(Activities::validate, small())
        .await
        .expect("Validate succeeds against a hung API");
    assert!(start.elapsed() < ACTIVITY_TIMEOUT, "Validate took {:?}", start.elapsed());
}

#[tokio::test]
async fn a_hung_bank_fails_the_call_inside_the_activity_timeout() {
    let server = MockServer::start().await;
    Mock::given(path_regex("^/api/internal/bank/"))
        .respond_with(ResponseTemplate::new(200).set_delay(HUNG))
        .with_priority(1)
        .mount(&server)
        .await;
    Mock::given(any()).respond_with(ResponseTemplate::new(200)).with_priority(2).mount(&server).await;

    let start = Instant::now();
    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(start.elapsed() < ACTIVITY_TIMEOUT, "Withdraw took {:?}", start.elapsed());
    assert!(!failure.is_non_retryable(), "a hung bank failed the withdrawal for good");
}

#[tokio::test]
async fn a_hung_api_and_bank_still_fail_the_call_inside_the_activity_timeout() {
    // The API and the bank are one server in this demo, so they slow down together.
    let server = MockServer::start().await;
    Mock::given(any()).respond_with(ResponseTemplate::new(200).set_delay(HUNG)).mount(&server).await;

    let start = Instant::now();
    let failure = bank_failure(environment(activities_for(&server)).run(Activities::withdraw, deposit()).await);

    assert!(start.elapsed() < ACTIVITY_TIMEOUT, "Withdraw took {:?}", start.elapsed());
    assert!(!failure.is_non_retryable(), "a hung server failed the withdrawal for good");
}

#[tokio::test]
async fn a_cancelled_activity_stops_early() {
    let server = bank_replying(200, r#"{"status":"ok","confirmation_id":"CONF-D"}"#).await;
    let environment = environment(activities_for(&server));
    environment.cancel();

    let result = environment.run(Activities::validate, small()).await;

    assert!(
        matches!(result, Err(ActivityEnvironmentError::Activity(ActivityError::Cancelled { .. }))),
        "Validate returned {result:?}, want a cancellation"
    );
}

#[tokio::test]
async fn bug_queues_reads_the_apis_list() {
    let server = MockServer::start().await;
    Mock::given(path("/api/internal/bug-queues"))
        .respond_with(ResponseTemplate::new(200).set_body_string(
            r#"[{"task_queue":"MoneyTransfer-bug-a","version":"v1"},{"task_queue":"MoneyTransfer-bug-b","version":"v2"}]"#,
        ))
        .mount(&server)
        .await;

    let queues = BackendClient::new(&server.uri()).unwrap().bug_queues().await.unwrap();

    assert_eq!(
        queues,
        [
            BugQueue { task_queue: "MoneyTransfer-bug-a".to_string(), version: "v1".to_string() },
            BugQueue { task_queue: "MoneyTransfer-bug-b".to_string(), version: "v2".to_string() },
        ]
    );
}

#[tokio::test]
async fn bug_queues_fails_on_an_error_status() {
    let server = MockServer::start().await;
    Mock::given(any()).respond_with(ResponseTemplate::new(503)).mount(&server).await;

    let result = BackendClient::new(&server.uri()).unwrap().bug_queues().await;

    assert!(result.is_err(), "bug_queues returned {result:?} on a 503");
}

#[tokio::test]
async fn without_a_backend_url_the_bank_is_an_outage() {
    let activities = Activities { backend: BackendClient::new("").unwrap(), bank: BankClient::new("").unwrap() };

    let failure = bank_failure(environment(activities).run(Activities::withdraw, deposit()).await);

    assert!(!failure.is_non_retryable());
}
