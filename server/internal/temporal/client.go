// Package temporal adapts the Temporal SDK client to what the HTTP handlers
// need.
//
// The server uses the default data converter with no codec, even when the
// Workers encrypt payloads: Workflow input arrives in plain JSON, and every
// Worker's codec passes unencrypted payloads through.
package temporal

import (
	"context"

	"go.temporal.io/sdk/client"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/server/internal/httpapi"
)

// Client is a connected Temporal client.
type Client struct {
	c client.Client
}

var _ httpapi.Temporal = (*Client)(nil)

// Dial connects once, at startup, and fails if Temporal can't be reached.
func Dial(options client.Options) (*Client, error) {
	c, err := client.Dial(options)
	if err != nil {
		return nil, err
	}
	return &Client{c: c}, nil
}

// StartWorkflow starts a transfer's Workflow and returns its run ID.
func (c *Client) StartWorkflow(ctx context.Context, req httpapi.StartRequest) (string, error) {
	run, err := c.c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       req.WorkflowID,
		TaskQueue:                req.TaskQueue,
		WorkflowExecutionTimeout: req.ExecutionTimeout,
		WorkflowTaskTimeout:      req.TaskTimeout,
	}, req.WorkflowType, req.Input)
	if err != nil {
		return "", err
	}
	return run.GetRunID(), nil
}

// SignalWorkflow sends a Signal with no arguments to the Workflow's current run.
func (c *Client) SignalWorkflow(ctx context.Context, workflowID, signalName string) error {
	return c.c.SignalWorkflow(ctx, workflowID, "", signalName, nil)
}

// Close closes the connection.
func (c *Client) Close() {
	c.c.Close()
}
