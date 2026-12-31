package banking;

import banking.Transfers.TransferInput;
import banking.Transfers.TransferResult;
import io.temporal.workflow.SignalMethod;
import io.temporal.workflow.WorkflowInterface;
import io.temporal.workflow.WorkflowMethod;

/** Moves money from one account to another. Its Workflow Type is AccountTransferWorkflow. */
@WorkflowInterface
public interface AccountTransferWorkflow {
    @WorkflowMethod
    TransferResult transfer(TransferInput input);

    /** A bank employee approves a transfer that's over the approval limit. */
    @SignalMethod(name = "approveTransfer")
    void approveTransfer();

    /** A bank employee denies a transfer that's over the approval limit. */
    @SignalMethod(name = "denyTransfer")
    void denyTransfer();
}
