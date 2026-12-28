//! The money transfer Workflow. Every scenario but Bug in Workflow runs it: the
//! bank decides whether a step fails.

use std::time::Duration;

use temporalio_macros::{workflow, workflow_methods};
use temporalio_sdk::{
    ActivityExecutionError, ApplicationFailure, SyncWorkflowContext, TimerResult, WorkflowContext,
    WorkflowResult, WorkflowTermination, workflows::select,
};

use crate::{
    activities::Activities,
    types::{
        BankRequest, TransferInput, TransferResult, activity_options, new_idempotency_key, set_step,
    },
};

const APPROVAL_LIMIT: f64 = 1_000.0;
const APPROVAL_SECONDS: u64 = 30;

/// Moves money from one account to another.
#[workflow]
#[derive(Default)]
pub struct AccountTransferWorkflow {
    decided: bool,
    approved: bool,
}

#[workflow_methods]
impl AccountTransferWorkflow {
    #[run(name = "AccountTransferWorkflow")]
    pub async fn run(
        ctx: &mut WorkflowContext<Self>,
        input: TransferInput,
    ) -> WorkflowResult<TransferResult> {
        let idempotency_key = new_idempotency_key(ctx);

        // Validate
        set_step(ctx, "Validate");
        ctx.execute_activity(Activities::validate, input.clone(), activity_options())
            .await?;

        // Large transfers wait for a bank employee's approval, before any money moves
        if input.amount > APPROVAL_LIMIT {
            set_step(ctx, "Approval");
            ctx.execute_activity(
                Activities::register_approval,
                input.clone(),
                activity_options(),
            )
            .await?;
            let decided = select! {
                result = ctx.wait_condition(|s| s.decided) => { result?; true }
                timer = ctx.timer(Duration::from_secs(APPROVAL_SECONDS)) => match timer {
                    TimerResult::Fired => false,
                    // A cancelled transfer ends Canceled, not ApprovalTimeout.
                    // Safeguard only: in SDK 1.4.0 the wait above returns the cancellation first.
                    TimerResult::Cancelled => return Err(WorkflowTermination::cancelled()),
                },
            };
            if !decided {
                ctx.execute_activity(Activities::remove_approval, (), activity_options())
                    .await?;
                return Err(failure(
                    format!("Approval not received within {APPROVAL_SECONDS} seconds"),
                    "ApprovalTimeout",
                ));
            }
            if !ctx.state(|s| s.approved) {
                return Err(failure(
                    "Transfer denied by a bank employee",
                    "ApprovalDenied",
                ));
            }
        }

        // Withdraw
        set_step(ctx, "Withdraw");
        let withdrawal = ctx
            .execute_activity(
                Activities::withdraw,
                BankRequest {
                    account: input.from_account.clone(),
                    amount: input.amount,
                    idempotency_key: idempotency_key.clone(),
                },
                activity_options(),
            )
            .await?;

        // Deposit, and undo the withdrawal if it fails for good
        set_step(ctx, "Deposit");
        let deposit = match ctx
            .execute_activity(
                Activities::deposit,
                BankRequest {
                    account: input.to_account.clone(),
                    amount: input.amount,
                    idempotency_key,
                },
                activity_options(),
            )
            .await
        {
            Ok(deposit) => deposit,
            // A cancelled transfer ends Canceled, without the undo.
            Err(error @ ActivityExecutionError::Cancelled(_)) => return Err(error.into()),
            Err(error) => {
                ctx.execute_activity(Activities::undo_withdraw, withdrawal, activity_options())
                    .await?;
                return Err(failure(reason(&error), "DepositFailed"));
            }
        };

        // Send notification
        let result = TransferResult {
            withdrawal_id: withdrawal.confirmation_id,
            deposit_id: deposit.confirmation_id,
        };
        set_step(ctx, "Send notification");
        ctx.execute_activity(
            Activities::send_notification,
            result.clone(),
            activity_options(),
        )
        .await?;
        Ok(result)
    }

    // A bank employee's decision arrives as a Signal
    #[signal(name = "approveTransfer")]
    pub fn approve_transfer(&mut self, _ctx: &mut SyncWorkflowContext<Self>) {
        self.decided = true;
        self.approved = true;
    }

    #[signal(name = "denyTransfer")]
    pub fn deny_transfer(&mut self, _ctx: &mut SyncWorkflowContext<Self>) {
        self.decided = true;
        self.approved = false;
    }
}

/// A non-retryable failure of this type, which ends the transfer.
fn failure(message: impl Into<String>, type_name: &str) -> WorkflowTermination {
    ApplicationFailure::builder(message.into())
        .type_name(type_name.to_string())
        .non_retryable(true)
        .build()
        .into()
}

/// The bank's message inside an Activity failure, without the "Activity
/// failed" wrapping around it.
fn reason(error: &ActivityExecutionError) -> String {
    error
        .failure()
        .and_then(|failure| failure.cause.as_ref())
        .map_or_else(|| error.to_string(), |cause| cause.message.clone())
}
