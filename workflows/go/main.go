// Command worker runs the money transfer Workflows and Activities.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/worker"

	"github.com/temporal-sa/temporal-demo-banking-app-money-transfer/workflows/go/transfer"
)

func main() {
	// Environment only: a developer's default CLI profile may point at a real
	// Cloud namespace.
	options, err := envconfig.LoadClientOptions(envconfig.LoadClientOptionsRequest{DisableFile: true})
	if err != nil {
		log.Fatalln("Unable to read the Temporal client settings:", err)
	}
	if options.HostPort == "" {
		options.HostPort = "localhost:7233"
	}
	if options.Namespace == "" {
		options.Namespace = "default"
	}
	if transfer.EncryptionEnabled() {
		log.Println("Encrypting payloads")
		options.DataConverter = converter.NewCodecDataConverter(
			converter.GetDefaultDataConverter(), transfer.NewEncryptionCodec(),
		)
	}

	c, err := client.Dial(options)
	if err != nil {
		log.Fatalln("Unable to connect to Temporal:", err)
	}
	defer c.Close()

	taskQueue := os.Getenv("TEMPORAL_TASK_QUEUE")
	if taskQueue == "" {
		taskQueue = "MoneyTransfer"
	}

	backendURL := os.Getenv("BANKING_BACKEND_URL")
	backend := transfer.NewBackendClient(backendURL, nil)
	activities := &transfer.Activities{Backend: backend, Bank: transfer.NewBankClient(backendURL)}

	// On SIGTERM (a deploy, a Kubernetes rollout) or Ctrl-C, stop polling and
	// give in-flight Activities up to WorkerStopTimeout to finish.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The main Worker runs every scenario but Bug in Workflow, on the shared queue.
	w := worker.New(c, taskQueue, worker.Options{WorkerStopTimeout: 10 * time.Second})
	w.RegisterWorkflow(transfer.AccountTransferWorkflow)
	w.RegisterActivity(activities)
	if err := w.Start(); err != nil {
		log.Fatalln("Unable to start the Worker:", err)
	}
	log.Printf("Go worker started, listening on task queue: %s", taskQueue)

	// Bug in Workflow runs on each browser's own queue, with its own Worker.
	// Run returns once ctx is done, after stopping those Workers.
	transfer.NewBugWorkerManager(c, activities, backend, nil).Run(ctx)
	w.Stop()
}
