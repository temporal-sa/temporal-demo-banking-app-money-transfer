//! The Bug in Workflow scenario's Workflow, in two versions registered under
//! the same Workflow Type, each on its own Worker.

use temporalio_macros::{workflow, workflow_methods};
use temporalio_sdk::{WorkflowContext, WorkflowResult};

use crate::{
    activities::Activities,
    types::{BankRequest, TransferInput, TransferResult, execute_activity, new_idempotency_key},
};

/// The Workflow Type of the Bug in Workflow scenario. Both versions below
/// register under it.
pub const BUG_WORKFLOW_TYPE: &str = "AccountTransferWorkflowRecoverableFailure";

/// The bug. To fix it by hand instead, set this to false and restart the
/// Worker: the stuck transfer carries on from where it stopped.
const SIMULATE_BUG: bool = true;

/// Version 1 of the Bug in Workflow code, with the bug. Version 2,
/// [`AccountTransferWorkflowRecoverableFailureFixed`], is the fix that
/// "Deploy code fix" runs.
#[workflow]
#[derive(Default)]
pub struct AccountTransferWorkflowRecoverableFailure;

#[workflow_methods]
impl AccountTransferWorkflowRecoverableFailure {
    #[run(name = BUG_WORKFLOW_TYPE)]
    pub async fn run(
        ctx: &mut WorkflowContext<Self>,
        input: TransferInput,
    ) -> WorkflowResult<TransferResult> {
        let idempotency_key = new_idempotency_key(ctx);

        execute_activity(ctx, Activities::validate, input.clone()).await?;
        let request = BankRequest::withdrawal(&input, &idempotency_key);
        let withdrawal = execute_activity(ctx, Activities::withdraw, request).await?;

        // A panic fails the Workflow Task, not the Workflow, so the transfer stays
        // Running and Temporal retries the task until the code is fixed.
        if SIMULATE_BUG {
            panic!("Simulated bug - fix me!");
        }

        let request = BankRequest::deposit(&input, &idempotency_key);
        let deposit = execute_activity(ctx, Activities::deposit, request).await?;
        let result = TransferResult {
            withdrawal_id: withdrawal.confirmation_id,
            deposit_id: deposit.confirmation_id,
        };
        execute_activity(ctx, Activities::send_notification, result.clone()).await?;
        Ok(result)
    }
}

/// Version 2 of the Bug in Workflow code: the same Workflow with the bug
/// removed. "Deploy code fix" runs it in a new Worker on the stuck transfer's
/// Task Queue. The new Worker replays the transfer's history (validate,
/// withdraw), which matches this code, and carries on with the deposit.
#[workflow]
#[derive(Default)]
pub struct AccountTransferWorkflowRecoverableFailureFixed;

#[workflow_methods]
impl AccountTransferWorkflowRecoverableFailureFixed {
    #[run(name = BUG_WORKFLOW_TYPE)]
    pub async fn run(
        ctx: &mut WorkflowContext<Self>,
        input: TransferInput,
    ) -> WorkflowResult<TransferResult> {
        let idempotency_key = new_idempotency_key(ctx);

        execute_activity(ctx, Activities::validate, input.clone()).await?;
        let request = BankRequest::withdrawal(&input, &idempotency_key);
        let withdrawal = execute_activity(ctx, Activities::withdraw, request).await?;

        let request = BankRequest::deposit(&input, &idempotency_key);
        let deposit = execute_activity(ctx, Activities::deposit, request).await?;
        let result = TransferResult {
            withdrawal_id: withdrawal.confirmation_id,
            deposit_id: deposit.confirmation_id,
        };
        execute_activity(ctx, Activities::send_notification, result.clone()).await?;
        Ok(result)
    }
}
