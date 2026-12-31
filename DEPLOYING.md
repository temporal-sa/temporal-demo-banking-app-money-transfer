# Deploying the Banking Transfer Demo

This guide is for whoever hosts the demo for other people. To run the demo on your own machine, see the [README](README.md). To present it, see the [RUNBOOK](RUNBOOK.md).

## Before you deploy

You need:

- A Temporal Cloud Namespace, and an API key that can use it. Ask the Step SA if you don't have one.
- A host that runs containers, with an HTTPS proxy in front of it.

## Ways to host it

| Where | Worker | How |
|---|---|---|
| The tmprl-demo.cloud catalog, which serves https://banking-app.tmprl-demo.cloud | Go | The catalog team runs it. Its setup isn't in this repo |
| Kubernetes on AWS, with [deploy/k8s](deploy/k8s/README.md) | Python | Run `./deploy/k8s/deploy.sh` from the `temporal-demo-banking-app-money-transfer` folder. It is preset to the tmprl-demo AWS account, the same host name and its Namespace, so change those before you use it anywhere else |
| Any machine with Docker Compose | Any of the eight | Create `cloud.env` as the README's [Temporal Cloud](README.md#temporal-cloud) section shows, then run `make demo CLOUD_ENV=cloud.env WORKER=<language>` from the `temporal-demo-banking-app-money-transfer` folder |

## What to expose

The server listens on two ports:

| Port | Setting | Who uses it | Expose it? |
|---|---|---|---|
| 8000 | `BANKING_PUBLIC_ADDR` | Browsers: the app, its API and its event streams | Yes, through your HTTPS proxy only |
| 8001 | `BANKING_INTERNAL_ADDR` | Workers: the fake bank, and the progress and approval reports at `/api/internal/*` | No. Keep it on a private network that only the Workers reach |

Set up the proxy in front of port 8000 like this:

1. Send `X-Forwarded-Proto: https`. The server then marks its session cookie Secure.
2. Turn off response buffering. The server already sends `X-Accel-Buffering: no`, which nginx follows.
3. Keep idle connections open for at least 15 seconds. The server sends a keep-alive on each event stream every 15 seconds.
4. Put the proxy's address range in `BANKING_TRUSTED_PROXIES`. See [Client IPs behind a proxy](#client-ips-behind-a-proxy).
5. Health check: `GET /api/health` on port 8000.

## Run one server, and any number of Workers

Run exactly one copy of the server. It keeps sessions, transfers and the open-transfer counts in memory, so a second copy would split them, and a browser would lose its transfers whenever the load balancer switched copies. Workers have no such limit: run as many as you like, all on the same Task Queue.

## Sessions

Each browser gets its own demo, so presenters who share a deployment don't see or reset each other's work in the app. In the Temporal UI, everyone shares the same Namespace and sees every Workflow.

- The server gives each browser an HttpOnly `banking_session` cookie with a random ID. It keeps that browser's scenario, transfers, events and pending approvals in memory. A cookie the server didn't create, or no longer remembers, gets a new session.
- A new session starts on **Happy Path**.
- A session idle for 30 minutes (`BANKING_SESSION_TTL`) is dropped, with its transfers and event streams. A server restart drops all sessions.
- **Reset**, or any change of scenario or settings, closes the session's event streams and forgets its transfers. Their Workflows keep running in Temporal.
- At 5,000 sessions (`BANKING_MAX_SESSIONS`), a new session pushes out the most idle one. Past 20 transfers (`BANKING_MAX_TRANSFERS_PER_SESSION`), a session forgets its oldest finished transfer.
- Every tab in a browser shares the cookie, so closing one tab doesn't end the session.
- Workflow IDs look like `transfer-<task queue>-<session tag>-<transfer id>`. The session tag is a hash of the session ID, so the session ID never reaches Temporal. The transfer ID is a UUID.
- Each Workflow has a 5-minute execution timeout (`BANKING_WORKFLOW_EXECUTION_TIMEOUT`), so a stuck transfer doesn't stay Running.
- Every browser listening to a transfer gets every event. A browser that reconnects gets the events after the last one it saw.
- The server reads `TEMPORAL_TASK_QUEUE` (default `MoneyTransfer`) and puts it in the Workflow ID. Set the same queue on the server and every Worker. Deployments can share a Namespace by using different queues.

Every Activity has a 5-second start-to-close timeout and retries without limit, except when the bank rejects the request. So if the Worker stops, a transfer waits and carries on when the Worker returns, as long as that's within the 5-minute execution timeout.

## Limits for public traffic

These limits protect a public deployment, and its Temporal usage, from abuse. The defaults leave plenty of room for a presenter clicking quickly.

| Setting | Default | What it limits |
|---|---|---|
| `BANKING_RATE_LIMIT_RPS`, `BANKING_RATE_LIMIT_BURST` | 20, 40 | Requests per second from one client IP, on any path. Over it: 429 with `Retry-After` |
| `BANKING_TRANSFER_RATE_LIMIT_RPS`, `BANKING_TRANSFER_RATE_LIMIT_BURST` | 1, 5 | Transfer starts per second from one client IP. Over it: 429 with `Retry-After` |
| `BANKING_MAX_BODY_BYTES` | 4096 | Request body size. Over it: 413 |
| `BANKING_MIN_TRANSFER_AMOUNT`, `BANKING_MAX_TRANSFER_AMOUNT` | 0.01, 1000000 | A transfer's amount. Outside it, an unknown account, or the same account twice: 422, and no Workflow starts |
| `BANKING_MAX_OPEN_TRANSFERS_PER_SESSION` | 3 | Unfinished transfers per browser. Over it: 429 until one finishes |
| `BANKING_MAX_OPEN_TRANSFERS` | 300 | Unfinished transfers on the server. Over it: 503 until one finishes |
| `BANKING_MAX_BUG_WORKERS` | 10 | Browsers running Bug in Workflow at once. Each gets its own Task Queue and a small Worker in every Worker process. Over it: 429. A place frees 6 minutes (the execution timeout plus 1 minute) after that browser's last Bug in Workflow transfer or **Deploy code fix** |
| `BANKING_TRUSTED_PROXIES` | none | Comma-separated IPs or CIDRs whose `X-Forwarded-For` header is trusted |

A transfer holds its place until any update ends it (completed, reversed, denied or failed) or its execution timeout passes. A reset doesn't free the place, because the Workflow keeps running. At the timeout, the server ends the transfer's event stream with `transfer_complete` and `final_status` `timed_out`.

The app sends no CORS headers and refuses a cross-origin POST with 403.

### How to set them

- **Docker Compose:** add the settings to `cloud.env`, or set them in your shell before `make demo`. For example, `BANKING_MAX_OPEN_TRANSFERS=100` in `cloud.env`.
- **deploy/k8s:** add a `--from-literal=NAME=value` line to the `kubectl create configmap` command in `apply_configmap` in `deploy/k8s/deploy.sh`. `deploy/k8s/configmap.yaml` isn't used.

### Client IPs behind a proxy

The client IP is the address that opened the connection, unless that address is a trusted proxy. Then it's the last `X-Forwarded-For` entry, which is the address that connected to the proxy.

Behind a proxy, set `BANKING_TRUSTED_PROXIES` to the proxy's address range. Without it, every visitor arrives from the proxy's address and shares one rate limit. `deploy.sh` refuses to deploy with it empty, unless you set `BANKING_ALLOW_SHARED_RATE_LIMIT=1`.

Leave it unset on your own machine. A `curl` from your machine arrives from the Docker network, and trusting that range would let it pick its own IP.

## Other server settings

| Setting | Default | What it does |
|---|---|---|
| `BANKING_PUBLIC_ADDR` | `:8000` | Address for browsers |
| `BANKING_INTERNAL_ADDR` | `:8001` | Address for Workers |
| `BANKING_STREAM_IDLE_TIMEOUT` | `5m` | Closes an event stream with no events for this long |
| `TEMPORAL_UI_URL` | `https://cloud.temporal.io` for a `tmprl.cloud` address | Where the app's **Temporal UI** links go. Set it to send visitors to a different UI |
| `TEMPORAL_UI_NAMESPACE` | `TEMPORAL_NAMESPACE` | The Namespace name in those links, if that UI names it differently |

Docker Compose doesn't pass `BANKING_PUBLIC_ADDR`, `BANKING_INTERNAL_ADDR` or `BANKING_STREAM_IDLE_TIMEOUT` to the server. To change them there, add them to the `backend` service's `environment` in `docker-compose.yml`.

## AWS Lambda Worker

The Python Worker also comes as an image for [Temporal Serverless Workers on AWS Lambda](https://docs.temporal.io/production-deployment/worker-deployments/serverless-workers/aws-lambda). The image is built and its code is tested, but it has never been deployed, so expect to fix things along the way.

It runs five scenarios. It doesn't run Bug in Workflow, which needs a long-running Worker for each browser. With only the Lambda Worker, a Bug in Workflow transfer waits and then times out after 5 minutes.

Steps:

1. Build the image from the `temporal-demo-banking-app-money-transfer` folder, for the Lambda's CPU type:

   ```bash
   docker build --platform linux/amd64 -f docker/worker-python-lambda.Dockerfile -t banking-demo-lambda-worker .
   ```

2. Push it to an Amazon ECR repository in your AWS account.
3. Create a Lambda function from that image. The image sets the handler, `banking_workflows.lambda_worker.lambda_handler`. Set its environment variables from the table below.
4. Publish a version of the function.
5. Follow the Temporal docs from [Configure IAM for Temporal invocation](https://docs.temporal.io/production-deployment/worker-deployments/serverless-workers/aws-lambda#configure-iam) onward: create the IAM role with an External ID, then create the Worker Deployment Version with the function's versioned ARN. The deployment name and build ID must match `TEMPORAL_WORKER_DEPLOYMENT_NAME` and `TEMPORAL_WORKER_BUILD_ID`. If you use the Temporal CLI, also set that version as current.

| Variable | Value |
|---|---|
| `TEMPORAL_ADDRESS` | Your Temporal Cloud address, with the port |
| `TEMPORAL_NAMESPACE` | Your Namespace |
| `TEMPORAL_API_KEY` | Your API key. The image holds no certificate files, so use an API key |
| `TEMPORAL_TASK_QUEUE` | The same queue as the server. Default `MoneyTransfer` |
| `TEMPORAL_WORKER_DEPLOYMENT_NAME` | Default `banking-transfer-demo` |
| `TEMPORAL_WORKER_BUILD_ID` | Set it, for example `1`. If it's unset, the Worker uses the Lambda function version, and `local-dev` outside Lambda |
| `TEMPORAL_WORKER_VERSIONING_BEHAVIOR` | `PINNED` (default) or `AUTO_UPGRADE` |
| `BANKING_BACKEND_URL` | The server's port 8001, as the Lambda reaches it. The fake bank and the progress reports live there, so without it every transfer stalls. Keep this port off the internet |
| `BANKING_ENCRYPT` | `1` to keep payload encryption on |

The `deploy/k8s` setup keeps port 8001 inside the cluster, so a Lambda can't reach it there. Run the server where the Lambda can reach port 8001 on a private network, for example in the same VPC.
