# Banking App Kubernetes Deploy

Basic single-environment deploy for `temporal-banking-app`.

It runs:

- `banking-app-server` — the Go server: the app and its API on port 8000, and the Worker callbacks on port 8001.
- `banking-app-worker-python` — Python Temporal worker on task queue `MoneyTransfer`. The same Worker also runs one small Bug in Workflow Worker per browser, on `MoneyTransfer-bug-<session tag>` queues, and gets that list from the server over port 8001. So Bug in Workflow also needs the `banking-app-internal` path below.

The `banking-app` Service and the IngressRoute carry port 8000 only. The Worker reaches port 8001 through the `banking-app-internal` Service, which nothing routes to from outside, and `networkpolicy.yaml` admits only the Worker to it. Never route `banking-app-internal` or port 8001: its routes let a caller post events and approvals for any transfer.

Before you deploy, add the Search Attribute `Step` (Keyword) to the Temporal Cloud Namespace.

The public URL is:

```text
https://banking-app.tmprl-demo.cloud
```

Deploy from the repo root:

```bash
TEMPORAL_CLOUD_NAMESPACE=demo-banking-app.a2dd6 \
TEMPORAL_ADDRESS=demo-banking-app.a2dd6.tmprl.cloud:7233 \
TEMPORAL_API_KEY=... \
BANKING_TRUSTED_PROXIES=10.0.0.0/16 \
./deploy/k8s/deploy.sh
```

Set `BANKING_TRUSTED_PROXIES` to the ingress controller's pod or VPC range, so the server's per-IP rate limits see each client's address; unset, every visitor shares the proxy's address and its limit, so `deploy.sh` stops with an error. To deploy like that anyway, set `BANKING_ALLOW_SHARED_RATE_LIMIT=1`, and `deploy.sh` warns and goes on.

The app links each transfer to its execution in the Temporal UI. By default the links go to Temporal Cloud's UI (`https://cloud.temporal.io`) for a `tmprl.cloud` address, in `TEMPORAL_CLOUD_NAMESPACE`. To send visitors to another UI, such as a public one they can open without a Temporal Cloud login, set `TEMPORAL_UI_URL`, and `TEMPORAL_UI_NAMESPACE` if that UI names the Namespace differently; `deploy.sh` writes both to the `banking-app-config` ConfigMap. [Limits for public traffic](../../DEPLOYING.md#limits-for-public-traffic) in DEPLOYING.md lists every limit the server takes, and how to set one here. `deploy.sh` deletes the `banking-app-backend` and `banking-app-frontend` Deployments and the `backend` and `banking-app-frontend` Services left over from an older version of this demo.
