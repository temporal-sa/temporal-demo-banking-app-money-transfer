//! The transfer's Activities. Each reports its progress to the browser, and
//! the money-moving ones call the bank.

use std::{future::Future, sync::Arc, time::Duration};

use temporalio_macros::activities;
use temporalio_sdk::{
    ApplicationFailure,
    activities::{ActivityContext, ActivityError},
};

use crate::{
    backend::{BackendClient, Event},
    bank::{BankClient, BankError},
    types::{BankConfirmation, BankRequest, TransferInput, TransferResult},
};

/// The attempt count the browser shows next to a retrying step. Activities
/// themselves have no attempt limit.
const EVENT_MAX_ATTEMPTS: u32 = 10;

/// What the Activities need, given to them when the Worker starts. Cheap to
/// clone: every clone shares the same HTTP connection pools.
#[derive(Clone)]
pub struct Activities {
    pub backend: BackendClient,
    pub bank: BankClient,
}

#[activities]
impl Activities {
    /// Checks the transfer.
    #[activity(name = "Validate")]
    pub async fn validate(self: Arc<Self>, ctx: ActivityContext, input: TransferInput) -> Result<(), ActivityError> {
        let id = workflow_id(&ctx);
        self.backend.emit(&id, Event::new("validate", "running")).await;
        pause(&ctx, Duration::from_secs(1)).await?;
        let detail = format!("Validated: {} -> {}", input.from_account, input.to_account);
        self.backend.emit(&id, Event::new("validate", "completed").detail(detail)).await;
        Ok(())
    }

    /// Takes the money out of the sending account.
    #[activity(name = "Withdraw")]
    pub async fn withdraw(
        self: Arc<Self>,
        ctx: ActivityContext,
        request: BankRequest,
    ) -> Result<BankConfirmation, ActivityError> {
        let (id, attempt) = (workflow_id(&ctx), ctx.info().attempt);
        self.backend.emit(&id, Event::new("withdraw", "running").attempt(attempt, EVENT_MAX_ATTEMPTS)).await;
        let call = self.bank.withdraw(&id, &request, attempt);
        let confirmation_id = match cancellable(&ctx, call).await? {
            Ok(confirmation_id) => confirmation_id,
            Err(error) => return Err(self.failed(&id, "withdraw", attempt, error).await),
        };
        let detail = format!("Withdrawn ${:.2} ({confirmation_id})", request.amount);
        self.backend.emit(&id, Event::new("withdraw", "completed").detail(detail)).await;
        Ok(BankConfirmation { confirmation_id })
    }

    /// Puts the money in the receiving account.
    #[activity(name = "Deposit")]
    pub async fn deposit(
        self: Arc<Self>,
        ctx: ActivityContext,
        request: BankRequest,
    ) -> Result<BankConfirmation, ActivityError> {
        let (id, attempt) = (workflow_id(&ctx), ctx.info().attempt);
        self.backend.emit(&id, Event::new("deposit", "running").attempt(attempt, EVENT_MAX_ATTEMPTS)).await;
        let call = self.bank.deposit(&id, &request, attempt);
        let confirmation_id = match cancellable(&ctx, call).await? {
            Ok(confirmation_id) => confirmation_id,
            Err(error) => return Err(self.failed(&id, "deposit", attempt, error).await),
        };
        let detail = format!("Deposited ${:.2} ({confirmation_id})", request.amount);
        self.backend.emit(&id, Event::new("deposit", "completed").detail(detail)).await;
        Ok(BankConfirmation { confirmation_id })
    }

    /// Reverses a withdrawal, given the bank's confirmation for it.
    #[activity(name = "UndoWithdraw")]
    pub async fn undo_withdraw(
        self: Arc<Self>,
        ctx: ActivityContext,
        withdrawal: BankConfirmation,
    ) -> Result<BankConfirmation, ActivityError> {
        let (id, attempt) = (workflow_id(&ctx), ctx.info().attempt);
        self.backend.emit(&id, Event::new("undo_withdraw", "running")).await;
        let call = self.bank.undo_withdraw(&id, &withdrawal.confirmation_id, attempt);
        let confirmation_id = match cancellable(&ctx, call).await? {
            Ok(confirmation_id) => confirmation_id,
            Err(error) => return Err(self.failed(&id, "undo_withdraw", attempt, error).await),
        };
        let detail = format!("Withdrawal {} reversed ({confirmation_id})", withdrawal.confirmation_id);
        self.backend.emit(&id, Event::new("undo_withdraw", "completed").detail(detail)).await;
        Ok(BankConfirmation { confirmation_id })
    }

    /// Tells the customer the transfer finished.
    #[activity(name = "SendNotification")]
    pub async fn send_notification(
        self: Arc<Self>,
        ctx: ActivityContext,
        result: TransferResult,
    ) -> Result<(), ActivityError> {
        pause(&ctx, Duration::from_secs(1)).await?;
        let detail = format!("Customer notified: Transfer completed successfully! Confirmation {}", result.deposit_id);
        self.backend
            .emit(&workflow_id(&ctx), Event::new("send_notification_success", "completed").detail(detail))
            .await;
        Ok(())
    }

    /// Puts the transfer on the Bank Operations tab.
    #[activity(name = "RegisterApproval")]
    pub async fn register_approval(
        self: Arc<Self>,
        ctx: ActivityContext,
        input: TransferInput,
    ) -> Result<(), ActivityError> {
        let id = workflow_id(&ctx);
        self.backend
            .emit(&id, Event::new("approval_wait", "running").detail("Awaiting bank employee approval..."))
            .await;
        self.backend.register_approval(&id, &input).await;
        Ok(())
    }

    /// Takes the transfer off the Bank Operations tab after a timeout.
    #[activity(name = "RemoveApproval")]
    pub async fn remove_approval(self: Arc<Self>, ctx: ActivityContext) -> Result<(), ActivityError> {
        let id = workflow_id(&ctx);
        self.backend.remove_approval(&id).await;
        self.backend
            .emit(
                &id,
                Event::new("approval_wait", "failed").detail("Approval timed out — transfer denied automatically"),
            )
            .await;
        Ok(())
    }
}

impl Activities {
    /// Reports the bank's refusal to the browser and turns it into an Activity
    /// failure. Temporal retries a 5xx, such as an outage, and doesn't retry a
    /// 4xx, such as an invalid account, so the Workflow can undo what's done.
    async fn failed(&self, id: &str, step: &str, attempt: u32, error: BankError) -> ActivityError {
        if !error.retryable() {
            self.backend.emit(id, Event::new(step, "failed").error(error.message.clone())).await;
            return ActivityError::application(
                ApplicationFailure::builder(error.message)
                    .type_name("BankRejected".to_string())
                    .non_retryable(true)
                    .build(),
            );
        }
        self.backend
            .emit(id, Event::new(step, "retrying").attempt(attempt, EVENT_MAX_ATTEMPTS).error(error.message.clone()))
            .await;
        ActivityError::application(
            ApplicationFailure::builder(error.message).type_name("BankUnavailable".to_string()).build(),
        )
    }
}

fn workflow_id(ctx: &ActivityContext) -> String {
    ctx.info().workflow_id.clone().unwrap_or_default()
}

/// Runs `work`, or stops early with a cancellation if the Activity is
/// cancelled.
async fn cancellable<T>(ctx: &ActivityContext, work: impl Future<Output = T>) -> Result<T, ActivityError> {
    tokio::select! {
        result = work => Ok(result),
        () = ctx.cancelled() => Err(ActivityError::cancelled()),
    }
}

/// Stands in for work that takes a while, and stops early if the Activity is
/// cancelled.
async fn pause(ctx: &ActivityContext, duration: Duration) -> Result<(), ActivityError> {
    cancellable(ctx, tokio::time::sleep(duration)).await
}
