#!/usr/bin/env bash
# Force CNPG to replace the demo authentication certificate in an ephemeral kind cluster.
set -euo pipefail
case "$(kubectl config current-context)" in
  kind-*) ;;
  *) echo "Expected a disposable kind cluster" >&2; exit 1 ;;
esac

serial() {
  kubectl exec "$1" -c pgbouncer -- openssl x509 -noout -serial -in /controller/configs/authUser/tls.crt
}

pods=$(kubectl get pods -l cnpg.io/cluster=pgbouncer-demo,cnpg.io/podRole=instance -o name)
[[ $(echo "$pods" | wc -w) -eq 2 ]]
before=$(kubectl get $pods -o jsonpath='{.items[*].status.initContainerStatuses[?(@.name=="pgbouncer")].containerID}')
old=$(serial "${pods%%$'\n'*}")
kubectl delete secret pgbouncer-demo-pooler
for attempt in {1..60}; do
  if new=$(kubectl get secret pgbouncer-demo-pooler -o jsonpath='{.data.tls\.crt}' 2>/dev/null |
      base64 -d | openssl x509 -noout -serial 2>/dev/null) && [[ "$new" != "$old" ]]; then
    updated=true
    for pod in $pods; do
      [[ "$(serial "$pod")" == "$new" ]] || updated=false
    done
    if [[ "$updated" == true ]]; then
      [[ "$before" == "$(kubectl get $pods -o jsonpath='{.items[*].status.initContainerStatuses[?(@.name=="pgbouncer")].containerID}')" ]]
      exit 0
    fi
  fi
  sleep 2
done
echo "The new CNPG authentication certificate did not reach both sidecars" >&2
exit 1
