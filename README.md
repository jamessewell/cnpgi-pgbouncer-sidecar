# PgBouncer sidecar for CloudNativePG

A CNPG-I plugin that injects PgBouncer into each PostgreSQL instance pod.
Clients reach the sidecar on port `6432`. PgBouncer connects only to PostgreSQL
at `127.0.0.1:5432` in the same pod. CNPG-managed Services route new connections
to the current primary or to replicas. Clients reconnect after failover.

The plugin uses native Kubernetes sidecars (enabled by default in Kubernetes
1.29 and newer) and CNPG-I Pod lifecycle hooks. The plugin Deployment needs
no Kubernetes API credentials. In managed mode each PgBouncer sidecar runs
CNPG's PgBouncer manager using the instance pod's ServiceAccount.

## Configure PgBouncer with a Pooler

The [example](examples/cluster.yaml) uses a standard CNPG `Pooler` with zero
standalone replicas. Point the Cluster plugin at it by name.

```yaml
# Cluster.spec
plugins:
  - name: pgbouncer-sidecar.paradedb.com
    parameters:
      poolerName: pgbouncer-demo-settings
```

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Pooler
metadata:
  name: pgbouncer-demo-settings
spec:
  cluster:
    name: pgbouncer-demo
  instances: 0
  serviceAccountName: pgbouncer-demo
  pgbouncer:
    poolMode: transaction
    parameters:
      default_pool_size: "10"
```

Use the same namespace and ServiceAccount as the Cluster. The default Cluster
ServiceAccount name is the Cluster name. CNPG binds the Pooler's Role to this
account so the sidecars can watch the Pooler and read its referenced Secrets.
CNPG handles the default authentication role, query and certificates. The
manager writes configuration and certificates to a private memory-backed
`/controller` volume and reloads PgBouncer as CNPG reconciles changes.

Edit `spec.pgbouncer` on the Pooler to change settings for **all** instances.
These commands pause and resume both pooled endpoints.

```sh
kubectl patch pooler pgbouncer-demo-settings --type merge -p '{"spec":{"pgbouncer":{"paused":true}}}'
kubectl patch pooler pgbouncer-demo-settings --type merge -p '{"spec":{"pgbouncer":{"paused":false}}}'
```

Keep the Pooler resource while any sidecar references it. Deleting it removes
the management source and its RBAC, and prevents sidecars from starting.
To retire it, remove the plugin or switch configuration modes, then confirm
the instance pods have rolled over before deleting the Pooler.

### How this differs from a standalone Pooler

- CNPG creates an empty Deployment and a Service with no endpoints. Use the
  Cluster's additional `rw` and `ro` Services on port `6432`. These select the
  PostgreSQL role. Every sidecar connects to its local instance regardless of
  `Pooler.spec.type`.
- The Cluster controls instance placement and count. Pooler Deployment settings,
  image selection, Service templates and PodMonitor selectors apply to the
  standalone resources. Scrape the instance pods on `pooler-metrics` (9127).
  The manager reads `spec.monitoring.tls.enabled` at startup.
- [The manager image](manager/Dockerfile) builds the CNPG 1.30.2 manager from
  checksum-pinned source. [The patch](manager/sidecar.patch) changes the backend,
  listen and admin port, checks the Cluster name and reads the metrics TLS
  setting. The installed operator is unmodified. Review the patch and rerun
  the kind tests when upgrading CNPG.
- PgBouncer contributes to whole-pod readiness. A missing Pooler, missing
  permissions or a failing sidecar can remove an instance from ordinary
  PostgreSQL Service endpoints as well as pooled ones.

## Build and run the example

Run these commands on a disposable kind cluster with CloudNativePG 1.30.2 and cert-manager installed.

```sh
go test ./...
docker build -t pgbouncer-sidecar-plugin:dev .
docker build -t pgbouncer-sidecar-manager:dev manager
kind load docker-image pgbouncer-sidecar-plugin:dev pgbouncer-sidecar-manager:dev --name <kind-cluster-name>
kubectl apply -f deploy/plugin.yaml
kubectl -n cnpg-system rollout status deployment/pgbouncer-sidecar
kubectl -n cnpg-system rollout restart deployment/cnpg-controller-manager
kubectl -n cnpg-system rollout status deployment/cnpg-controller-manager
kubectl apply -f examples/cluster.yaml
kubectl wait --for=condition=Ready cluster/pgbouncer-demo --timeout=5m
```

The deployment assumes CNPG is installed in `cnpg-system`. Adjust the namespace,
operator Deployment name, and certificate DNS name for other installations.
Set `PGBOUNCER_MANAGER_IMAGE` on the plugin Deployment to use a published build
of the managed image. Run `bash test/managed.sh` only on the disposable example.
It changes the pool size and pauses and resumes both sidecars.

In one terminal, run `kubectl port-forward svc/pgbouncer-demo-pool-rw 6432:6432`.
Use another terminal to connect through the sidecar.

```sh
PGPASSWORD="$(kubectl get secret pgbouncer-demo-app -o jsonpath='{.data.password}' | base64 -d)" \
  psql 'host=localhost port=6432 dbname=app user=app sslmode=require' \
  -c 'SELECT current_user, pg_is_in_recovery()'
```

The pooled `rw` endpoint should report `false`. The analogous `ro` endpoint
should report `true`. For a switchover check, promote the replica and rerun the
query. Test through the Service address from inside Kubernetes because
`kubectl port-forward` attaches to one pod and must be restarted after promotion.

## Existing Secret-based installations

Use exactly one of `poolerName` or `configSecret`. With `configSecret`, the
plugin continues to run plain PgBouncer from the Secret in the Cluster's
namespace. Provide `pgbouncer.ini` and all referenced files under the
read-only mount `/etc/pgbouncer-sidecar`. Set `listen_port = 6432`, use
`127.0.0.1:5432` for PostgreSQL and disable Unix sockets or provide a writable
directory. Configure authentication and TLS yourself. Reload PgBouncer or
roll the pods after changes. The `PGBOUNCER_IMAGE` override applies only to
this mode and must provide `/usr/bin/pgbouncer` for a non-root user.
