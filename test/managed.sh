#!/usr/bin/env bash
# Integration checks for a disposable installation of examples/cluster.yaml.
set -euo pipefail

pooler=pgbouncer-demo-settings
pods=$(kubectl get pods -l cnpg.io/cluster=pgbouncer-demo,cnpg.io/podRole=instance -o name)
[[ $(echo "$pods" | wc -w) -eq 2 ]]
[[ $(kubectl get deployment "$pooler" -o jsonpath='{.spec.replicas}') == 0 ]]

sidecar_ids() {
  kubectl get $pods -o jsonpath='{range .items[*]}{.status.initContainerStatuses[?(@.name=="pgbouncer")].containerID}{"\n"}{end}'
}

wait_for_admin() {
  local pod=$1 query=$2 expected=$3 result
  for attempt in {1..30}; do
    if result=$(kubectl exec "$pod" -c pgbouncer -- psql -XAt -v ON_ERROR_STOP=1 -c "$query") &&
       grep -Fq "$expected" <<< "$result"; then
      echo "$pod $expected"
      return
    fi
    sleep 1
  done
  echo "$pod did not report $expected" >&2
  return 1
}

original=$(sidecar_ids)
kubectl patch pooler "$pooler" --type merge -p '{"spec":{"pgbouncer":{"parameters":{"default_pool_size":"17"},"paused":true}}}'
for pod in $pods; do
  wait_for_admin "$pod" 'SHOW CONFIG' 'default_pool_size|17|'
  wait_for_admin "$pod" 'SHOW STATE' 'paused|yes'
done
kubectl patch pooler "$pooler" --type merge -p '{"spec":{"pgbouncer":{"parameters":{"default_pool_size":"10"},"paused":false}}}'
for pod in $pods; do
  wait_for_admin "$pod" 'SHOW CONFIG' 'default_pool_size|10|'
  wait_for_admin "$pod" 'SHOW STATE' 'paused|no'
done
[[ "$original" == "$(sidecar_ids)" ]]
