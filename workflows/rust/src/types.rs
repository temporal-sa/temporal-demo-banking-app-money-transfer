//! The data the Workflows and Activities pass around, and the settings both
//! Workflows share. Field names match the API's JSON.

use std::time::Duration;

use serde::{Deserialize, Serialize};
use temporalio_common::{ActivityDefinition, search_attributes::SearchAttributeKey};
use temporalio_sdk::{ActivityExecutionError, ActivityOptions, WorkflowContext};

/// Used when TEMPORAL_TASK_QUEUE is not set.
pub const TASK_QUEUE: &str = "MoneyTransfer";

/// How long a stopping Worker gives its running Activities before it cancels
/// them. Every Worker stops at once, so this fits in Docker's 10 s grace period.
pub const STOP_TIMEOUT: Duration = Duration::from_secs(5);

/// Runs an Activity with the options every Activity in this demo uses.
#[expect(clippy::result_large_err, reason = "the SDK's own error type")]
pub fn execute_activity<W, A: ActivityDefinition>(
    ctx: &WorkflowContext<W>,
    definition: A,
    input: impl Into<A::Input>,
) -> impl Future<Output = Result<A::Output, ActivityExecutionError>> {
    // This demo uses Temporal's default Retry Policy. To adjust retries, set a RetryPolicy.
    // See https://docs.temporal.io/encyclopedia/retry-policies
    let options = ActivityOptions::start_to_close_timeout(Duration::from_secs(5));
    ctx.execute_activity(definition, input, options)
}

const STEP: SearchAttributeKey<String> = SearchAttributeKey::keyword("Step");

/// Records the step in the Step Search Attribute, so it can be filtered on in
/// the Temporal UI.
pub fn set_step<W>(ctx: &WorkflowContext<W>, step: &str) {
    ctx.upsert_search_attributes([STEP.value_set(step.to_string())]);
}

/// A random key that stays the same when the Workflow replays. The bank uses
/// it to spot a retried withdraw or deposit.
pub fn new_idempotency_key<W>(ctx: &WorkflowContext<W>) -> String {
    ctx.uuid4()
}

/// What the app sends to start a transfer.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TransferInput {
    pub amount: f64,
    pub from_account: String,
    pub to_account: String,
}

/// A withdraw or deposit at the bank. The idempotency key lets the bank spot a
/// retried call.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BankRequest {
    pub account: String,
    pub amount: f64,
    pub idempotency_key: String,
}

impl BankRequest {
    /// The withdraw from the sender's account.
    pub fn withdrawal(input: &TransferInput, idempotency_key: &str) -> Self {
        Self::new(&input.from_account, input.amount, idempotency_key)
    }

    /// The deposit into the recipient's account.
    pub fn deposit(input: &TransferInput, idempotency_key: &str) -> Self {
        Self::new(&input.to_account, input.amount, idempotency_key)
    }

    fn new(account: &str, amount: f64, idempotency_key: &str) -> Self {
        Self {
            account: account.to_string(),
            amount,
            idempotency_key: idempotency_key.to_string(),
        }
    }
}

/// The bank's record of a withdraw, deposit or undo.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct BankConfirmation {
    pub confirmation_id: String,
}

/// What a finished transfer returns: the bank's confirmation for each side.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TransferResult {
    pub withdrawal_id: String,
    pub deposit_id: String,
}
