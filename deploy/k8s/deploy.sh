#!/usr/bin/env bash
#
# Build, push, and roll out the Banking app demo.

set -euo pipefail

REGION="${AWS_REGION:-us-west-1}"
ACCOUNT="${AWS_ACCOUNT_ID:-429214323166}"
NAMESPACE="${K8S_NAMESPACE:-temporal-banking-app}"
APP_REPO="${APP_ECR_REPOSITORY:-temporal-banking-app}"
WORKER_REPO="${WORKER_ECR_REPOSITORY:-temporal-banking-app-worker-python}"
TEMPORAL_SECRET_NAME="${TEMPORAL_SECRET_NAME:-banking-app-secrets}"
TEMPORAL_CLOUD_NAMESPACE="${TEMPORAL_CLOUD_NAMESPACE:-${TEMPORAL_NAMESPACE:-demo-banking-app.a2dd6}}"
TEMPORAL_ADDRESS_VALUE="${TEMPORAL_ADDRESS:-${TEMPORAL_ENDPOINT:-${TEMPORAL_CLOUD_NAMESPACE}.tmprl.cloud:7233}}"
TEMPORAL_TASK_QUEUE_VALUE="${TEMPORAL_TASK_QUEUE:-MoneyTransfer}"
# The ingress controller's pod or VPC range. Unset, every client shares the
# proxy's IP, and so its rate limit: deploy.sh refuses that unless
# BANKING_ALLOW_SHARED_RATE_LIMIT=1.
TRUSTED_PROXIES="${BANKING_TRUSTED_PROXIES:-}"
# The Temporal UI the app links to, and the Namespace as that UI names it.
# Empty, the server picks Temporal Cloud's UI for a tmprl.cloud address and
# TEMPORAL_NAMESPACE.
TEMPORAL_UI_URL_VALUE="${TEMPORAL_UI_URL:-}"
TEMPORAL_UI_NAMESPACE_VALUE="${TEMPORAL_UI_NAMESPACE:-}"
TAG="${IMAGE_TAG:-$(date +%Y%m%d-%H%M%S)}"
BUILD_IMAGES="${BUILD_IMAGES:-1}"

REGISTRY="${ACCOUNT}.dkr.ecr.${REGION}.amazonaws.com"
APP_IMAGE="${REGISTRY}/${APP_REPO}"
WORKER_IMAGE="${REGISTRY}/${WORKER_REPO}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

cd "${ROOT}"

if [[ -z "${TRUSTED_PROXIES}" ]]; then
  cat >&2 <<'MSG'
BANKING_TRUSTED_PROXIES is empty.

Without it the server can't see each visitor's IP behind the ingress, so
every visitor shares one rate limit and one busy visitor throttles the
rest. Set it to the ingress controller's pod or VPC range, for example
BANKING_TRUSTED_PROXIES=10.0.0.0/16.

To deploy with one shared limit anyway, set BANKING_ALLOW_SHARED_RATE_LIMIT=1.
MSG
  if [[ "${BANKING_ALLOW_SHARED_RATE_LIMIT:-}" != "1" ]]; then
    exit 1
  fi
  echo "WARNING: deploying with BANKING_TRUSTED_PROXIES empty; every visitor shares one rate limit." >&2
fi

ensure_ecr_repo() {
  local repo="$1"
  if ! aws ecr describe-repositories --region "${REGION}" --repository-names "${repo}" >/dev/null 2>&1; then
    aws ecr create-repository --region "${REGION}" --repository-name "${repo}" >/dev/null
  fi
}

apply_configmap() {
  kubectl create configmap banking-app-config \
    --namespace "${NAMESPACE}" \
    --from-literal=BANKING_BACKEND_URL=http://banking-app-internal:8001 \
    --from-literal=BANKING_TRUSTED_PROXIES="${TRUSTED_PROXIES}" \
    --from-literal=TEMPORAL_ADDRESS="${TEMPORAL_ADDRESS_VALUE}" \
    --from-literal=TEMPORAL_NAMESPACE="${TEMPORAL_CLOUD_NAMESPACE}" \
    --from-literal=TEMPORAL_TASK_QUEUE="${TEMPORAL_TASK_QUEUE_VALUE}" \
    --from-literal=TEMPORAL_UI_URL="${TEMPORAL_UI_URL_VALUE}" \
    --from-literal=TEMPORAL_UI_NAMESPACE="${TEMPORAL_UI_NAMESPACE_VALUE}" \
    --dry-run=client \
    --output yaml \
    | kubectl apply -f -
}

apply_temporal_secret() {
  if [[ -z "${TEMPORAL_API_KEY:-}" ]]; then
    echo "TEMPORAL_API_KEY is required" >&2
    exit 1
  fi

  kubectl create secret generic "${TEMPORAL_SECRET_NAME}" \
    --namespace "${NAMESPACE}" \
    --from-literal=TEMPORAL_API_KEY="${TEMPORAL_API_KEY}" \
    --dry-run=client \
    --output yaml \
    | kubectl apply -f -
}

if [[ "${BUILD_IMAGES}" == "1" ]]; then
  ensure_ecr_repo "${APP_REPO}"
  ensure_ecr_repo "${WORKER_REPO}"

  aws ecr get-login-password --region "${REGION}" \
    | docker login --username AWS --password-stdin "${REGISTRY}"

  docker buildx build --platform linux/amd64 \
    -f docker/server.Dockerfile \
    -t "${APP_IMAGE}:${TAG}" \
    -t "${APP_IMAGE}:latest" \
    --push .

  docker buildx build --platform linux/amd64 \
    -f docker/worker-python.Dockerfile \
    -t "${WORKER_IMAGE}:${TAG}" \
    -t "${WORKER_IMAGE}:latest" \
    --push .
fi

kubectl apply -f deploy/k8s/namespace.yaml
apply_temporal_secret
apply_configmap
kubectl apply -f deploy/k8s/service.yaml
kubectl apply -f deploy/k8s/certificate.yaml
kubectl apply -f deploy/k8s/networkpolicy.yaml
kubectl apply -f deploy/k8s/deployment.yaml
kubectl apply -f deploy/k8s/ingressroute.yaml

# The Python API and the nginx frontend this replaces.
kubectl delete deployment banking-app-backend banking-app-frontend -n "${NAMESPACE}" --ignore-not-found
kubectl delete service backend banking-app-frontend -n "${NAMESPACE}" --ignore-not-found

kubectl set image deployment/banking-app-server server="${APP_IMAGE}:${TAG}" -n "${NAMESPACE}"
kubectl set image deployment/banking-app-worker-python worker="${WORKER_IMAGE}:${TAG}" -n "${NAMESPACE}"

kubectl rollout status deployment/banking-app-server -n "${NAMESPACE}" --timeout=300s
kubectl rollout status deployment/banking-app-worker-python -n "${NAMESPACE}" --timeout=300s

echo "Deployed ${TAG}"
echo "https://banking-app.tmprl-demo.cloud"
echo "Temporal namespace: ${TEMPORAL_CLOUD_NAMESPACE}"
