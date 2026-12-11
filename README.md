# PgBouncer sidecar for CloudNativePG

A CNPG-I plugin that injects PgBouncer into each PostgreSQL instance pod.
Clients reach the sidecar on port `6432`. PgBouncer connects only to PostgreSQL
at `127.0.0.1:5432` in the same pod. CNPG-managed Services route new connections
to the current primary or to replicas. Clients reconnect after failover.

The plugin uses native Kubernetes sidecars (enabled by default in Kubernetes
1.29 and newer) and CNPG-I Pod lifecycle hooks. It does not need Kubernetes API
credentials. PgBouncer mounts only its configuration Secret.

## Build and run the example

On a kind cluster with CloudNativePG and cert-manager installed:

```sh
go test ./...
docker build -t pgbouncer-sidecar-plugin:dev .
kind load docker-image pgbouncer-sidecar-plugin:dev --name <kind-cluster-name>
kubectl apply -f deploy/plugin.yaml
kubectl -n cnpg-system rollout status deployment/pgbouncer-sidecar
kubectl -n cnpg-system rollout restart deployment/cnpg-controller-manager
kubectl -n cnpg-system rollout status deployment/cnpg-controller-manager
kubectl apply -f examples/cluster.yaml
kubectl wait --for=condition=Ready cluster/pgbouncer-demo --timeout=5m
```

The deployment assumes CNPG is installed in `cnpg-system`. Adjust the namespace,
operator Deployment name, and certificate DNS name for other installations.

In one terminal, run `kubectl port-forward svc/pgbouncer-demo-pool-rw 6432:6432`.
In another terminal, connect through the sidecar:

```sh
PGPASSWORD="$(kubectl get secret pgbouncer-demo-app -o jsonpath='{.data.password}' | base64 -d)" \
  psql 'host=localhost port=6432 dbname=app user=app' \
  -c 'SELECT current_user, pg_is_in_recovery()'
```

The pooled `rw` endpoint should report `false`. The analogous `ro` endpoint
should report `true`. For a switchover check, promote the replica and rerun the
query. Test through the Service address from inside Kubernetes because
`kubectl port-forward` attaches to one pod and must be restarted after promotion.

## Configuration

`spec.plugins[].parameters.configSecret` names a Secret in the Cluster's
namespace. Supply `pgbouncer.ini` and any referenced files. They are mounted at
`/etc/pgbouncer-sidecar`. Set `listen_port = 6432` and keep the upstream address
on loopback. The example disables PgBouncer's Unix socket so the read-only
filesystem suffices. For custom images, set `PGBOUNCER_IMAGE` on the plugin
Deployment. The image must provide `/usr/bin/pgbouncer` and run as a non-root user.

The demo uses an `auth_query` in the `app` database and SCRAM authentication as
the original PostgreSQL role. Its SQL runs during initial cluster bootstrap.
For an existing cluster, install the lookup role and function separately before
enabling the plugin. Use generated credentials and configure client TLS for
production. For Secret changes, reload PgBouncer or roll the database pods.

PgBouncer contributes to whole-pod readiness. A failing sidecar may therefore
remove the instance from ordinary CNPG Service endpoints as well as pooled ones.
