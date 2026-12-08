#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
cluster="${KIND_CLUSTER:-hadecl}"
export KUBECONFIG="${KIND_KUBECONFIG:-/tmp/${cluster}-kind.kubeconfig}"
ctx="kind-${cluster}"
image="${DECLARATIVE_IMAGE:-holyarrs-declarative:dev}"
holyarrs_image="${HOLYARRS_IMAGE:-holyarrs/holyarrs:latest}"
manifest="$root/deploy/kubernetes/holyarrs-with-declarative.yaml"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

k() { kubectl --context "$ctx" "$@"; }

if ! kind get clusters 2>/dev/null | grep -qx "$cluster"; then
  kind create cluster --name "$cluster" --kubeconfig "$KUBECONFIG" --wait 120s
fi

kind load docker-image "$image" --name "$cluster"

api_key="hak_$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=')"
sed \
  -e "s#ghcr.io/OWNER/holyarrs-declarative:latest#${image}#" \
  -e "s#image: holyarrs/holyarrs:.*#image: ${holyarrs_image}#" \
  -e "s#hak_REPLACE_WITH_hak_AND_43_RANDOM_BASE64URL_CHARACTERS#${api_key}#" \
  -e "s#change-me-owner-password#k8s-test-owner-password#" \
  "$manifest" >"$work/manifest.yaml"

k apply -f "$work/manifest.yaml"
k -n media rollout status statefulset/holyarrs --timeout=300s
echo "$api_key" >"$work/api_key"

k -n media wait --for=condition=Ready pod/holyarrs-0 --timeout=300s
echo "pod ready; waiting for the first reconcile"
for _ in $(seq 1 120); do
  if k -n media logs holyarrs-0 -c declarative 2>/dev/null | grep -q 'msg=applied'; then
    break
  fi
  sleep 2
done
k -n media logs holyarrs-0 -c declarative | tail -20
k -n media get pod holyarrs-0 -o jsonpath='{range .spec.containers[*]}{.name}{" runAsUser="}{.securityContext.runAsUser}{" readOnlyRootFilesystem="}{.securityContext.readOnlyRootFilesystem}{"\n"}{end}'
cp "$work/api_key" "$here/.k8s-api-key"
chmod 600 "$here/.k8s-api-key"
