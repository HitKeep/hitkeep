# HitKeep Helm Chart

This chart deploys the HitKeep single-binary service on Kubernetes.

## Kubernetes Guide

### Rationale

HitKeep follows the standard Helm pattern used by major charts: the chart emits a Service and (optionally) an Ingress, while the reverse proxy/ingress controller is provided by the cluster. This keeps the chart simple, avoids bundling a proxy, and fits most Kubernetes setups.

### Install (OCI via GHCR)

Use the [Kubernetes guide](https://hitkeep.com/guides/installation/kubernetes/) for commands matching the current published release.

Future chart publications use `oci://ghcr.io/hitkeep/charts/hitkeep`. Releases through `2.14.2` remain available from `oci://ghcr.io/pascalebeier/charts/hitkeep`.

### Minimal values

```
env:
  HITKEEP_PUBLIC_URL: "https://analytics.example.com"

extraEnv:
  - name: HITKEEP_JWT_SECRET
    valueFrom:
      secretKeyRef:
        name: hitkeep-secrets
        key: jwt-secret
```

### Core configuration

- `domain`: convenience host for basic ingress (used when `ingress.hosts` is empty)
- `image.tag`: defaults to the chart app version, without a leading `v`
- `service.type`: `ClusterIP` (default), `LoadBalancer`, or `NodePort`
- `ingress.enabled`: creates an Ingress resource for your cluster's controller
- `ingress.className`: leave empty to use the cluster default
- `ingress.annotations`: controller-specific settings (cert-manager, auth, etc.)
- `customTrackingDomains.enabled`: configures HitKeep custom tracking domain runtime settings
- `customTrackingDomains.ingress.enabled`: creates a tracking-only Ingress for static custom tracker hosts
- `env.HITKEEP_PUBLIC_URL`: set to the browser-visible URL, including any path prefix
- `env.HITKEEP_TRUSTED_PROXIES` accepts comma-separated ingress proxy CIDRs. No pod CIDR is trusted by default. Restrict access to those proxies, have them set `X-Forwarded-For` and strip or overwrite `X-Forwarded-Host` and `X-Forwarded-Proto`. HitKeep skips trusted hops from right to left.
- `extraEnv`: use this for secret-backed values such as `HITKEEP_JWT_SECRET`
- `persistence.*`: PVC settings for `/var/lib/hitkeep/data`
- The startup and liveness probes use `/healthz`. The writer finishes startup migrations before serving HTTP. Readiness uses `/readyz` and returns `503` if the process is a follower or a shared or open tenant database is unavailable.

By default, the chart stores the shared DuckDB database, tenant DuckDB databases, retention archives, QR Code graphic assets, and optional spam-list cache below the persistent mount:

- `HITKEEP_DB_PATH=/var/lib/hitkeep/data/hitkeep.db`
- `HITKEEP_DATA_PATH=/var/lib/hitkeep/data`
- `HITKEEP_ARCHIVE_PATH=/var/lib/hitkeep/data/archive`
- `HITKEEP_SPAM_FILTER_PATH=/var/lib/hitkeep/data/spam-filter.json`
- `HITKEEP_DB_RECOVERY_PATH=/var/lib/hitkeep/data/recovery` (derived from `HITKEEP_DATA_PATH` unless overridden)

Override those keys in `env` only when you also change the matching storage layout.

The recovery directory contains permission-restricted database/WAL bundles and resumable markers. It is intentionally persistent and is not pruned by `HITKEEP_BACKUP_RETENTION`; apply a separate access-control and retention policy.

### Single writer and recovery

Keep `replicaCount: 1`. The chart can render multiple replicas. At startup, only the leader opens DuckDB and starts the queue and workers. An elected follower cannot take over those services automatically. It fails readiness and can block an ordered rollout. With persistence enabled, the chart requests a separate claim per ordinal. Gossip does not replicate the data.

Use `replicaCount: 0` only for a planned stop. Before reducing replicas, pause writes and automation, let the queue drain, verify claim retention and check the backing volume's reclaim policy. Stop if `whenScaled: Delete` could remove a claim or the only copy is on `emptyDir`. Verify a backup in isolation first.

For an existing multi-replica release, follow the [Kubernetes recovery guide](https://hitkeep.com/guides/installation/kubernetes/) before upgrading.

1. Preserve every claim. Compare control and tenant data with known counts in isolated copies. Stop if copies diverge or ownership is unclear. Leadership and ordinal zero alone cannot establish which copy to use.
2. Stop the old StatefulSet and confirm every old writer has exited. Preserve the namespace, StatefulSet name and mount paths. Verify the claim UID and backing volume for `data-<statefulset-name>-0`. If the verified copy belongs to another ordinal, prepare a separate protected volume for recovery.
3. Remove legacy join settings. Upgrade with zero replicas, check the mapping, then start one. Avoid automatic or manual rollback to a multi-replica revision. Scaling the workload leaves the saved Helm revision unchanged.
4. Verify `/readyz`, one ready Service endpoint, a single set of workers, a known historical count and a new test pageview in the report. Retain the originals until verification succeeds.

### Ingress (standard cluster setup)

```
domain: analytics.example.com

ingress:
  enabled: true
  className: "" # use cluster default
```

### Advanced Ingress (multiple hosts/paths)

```
ingress:
  enabled: true
  hosts:
    - host: analytics.example.com
      paths:
        - path: /
          pathType: Prefix
```

### LoadBalancer (no ingress controller)

```
service:
  type: LoadBalancer

ingress:
  enabled: false
```

### TLS with cert-manager (Let’s Encrypt)

This assumes cert-manager is installed and a ClusterIssuer exists.

```
ingress:
  enabled: true
  annotations:
    cert-manager.io/cluster-issuer: "letsencrypt-prod"
  tls:
    - hosts:
        - analytics.example.com
      secretName: hitkeep-tls
```

### Custom tracking domains

Custom tracking domains work in Kubernetes with the same HitKeep dashboard flow as other self-hosted installs. The chart does not install an ingress controller or Caddy. It configures the HitKeep pod and can emit a separate tracking-only Ingress for static hostnames managed by your cluster ingress controller.

Use external TLS mode when cert-manager, nginx ingress, Traefik, a cloud load balancer, or another certificate manager terminates TLS:

```
customTrackingDomains:
  enabled: true
  tlsMode: external
  # Empty defaults to the host from env.HITKEEP_PUBLIC_URL.
  # Set this when tracker domains point at a separate ingress hostname or IP.
  dnsTarget: ""
  ingress:
    enabled: true
    className: nginx
    annotations:
      cert-manager.io/cluster-issuer: letsencrypt-prod
    hosts:
      - host: tracker.customer-one.example
      - host: tracker.customer-two.example
    tls:
      - hosts:
          - tracker.customer-one.example
          - tracker.customer-two.example
        secretName: hitkeep-tracking-tls
```

The tracking Ingress only routes `/hk.js`, `/hk-vitals.js`, `/ingest`, `/ingest/event`, `/ingest/web-vitals`, and `/ingest/visible-time` to HitKeep. Other paths have no chart-generated rule, and HitKeep still returns `404` for dashboard/API routes on tracking hosts if a controller forwards them.

Use Caddy mode only when an external Caddy deployment handles on-demand TLS and calls HitKeep's ask endpoint:

```
customTrackingDomains:
  enabled: true
  tlsMode: caddy-on-demand
  caddyAskToken:
    existingSecret: hitkeep-caddy-ask
    existingSecretKey: token
```

For Caddy on-demand TLS, keep `customTrackingDomains.ingress.enabled=false` unless your Caddy ingress setup explicitly uses Kubernetes Ingress objects for those hostnames. Configure Caddy with `ask http://<hitkeep-service>/internal/caddy/on-demand-tls/<token>` and do not run Caddy on-demand TLS without the ask gate.

### Persistence

The chart mounts a PVC at `/var/lib/hitkeep/data` by default.

```
persistence:
  enabled: true
  size: 10Gi
  accessMode: ReadWriteOnce
```

### Optional MCP and AI configuration

HitKeep 2.25.0 can expose the read-only MCP endpoint, optional AI-backed Opportunity features, and the optional Ask AI dashboard assistant when you configure them explicitly. <!-- x-release-please-version -->

```
env:
  HITKEEP_MCP_ENABLED: "true"
  HITKEEP_MCP_PATH: "/mcp"
  HITKEEP_MCP_MAX_RANGE_DAYS: "366"
  HITKEEP_AI_ENABLED: "true"
  HITKEEP_ASK_AI_ENABLED: "true"
  HITKEEP_AI_PROVIDER: "openai-compatible"
  HITKEEP_AI_MODEL: "gpt-4.1-mini"

extraEnv:
  - name: HITKEEP_AI_API_KEY
    valueFrom:
      secretKeyRef:
        name: hitkeep-ai
        key: api-key
```

### Optional backups and spam-list refresh

Local backups are disabled until `HITKEEP_BACKUP_PATH` is set. Keep local backup output on persistent storage or use an `s3://` destination with the S3 environment variables.

```
env:
  HITKEEP_BACKUP_PATH: "/var/lib/hitkeep/data/backups"
  HITKEEP_BACKUP_INTERVAL: "60"
  HITKEEP_BACKUP_RETENTION: "24"
  HITKEEP_SPAM_FILTER_AUTO_UPDATE: "true"
  HITKEEP_SPAM_FILTER_UPDATE_INTERVAL: "1440"
```
