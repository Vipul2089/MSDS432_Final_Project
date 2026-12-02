# ADR-0015: Deploy to GKE with Kustomize, one OpenSearch node and Cloud Storage through its S3 API

- Status: Accepted
- Date: 2026-12-02
- Deciders: Group 6
- Related: [HLD §7.2](../design/hld.md#72-cloud-gke), [LLD §8](../design/lld.md#8-health-endpoints-and-probes),
  [ADR-0009](0009-single-module-single-image.md), [ADR-0012](0012-watchdog-based-liveness-probe.md),
  [GKE guide](../guides/gke-deployment.md)

## Context

The HLD planned the cloud deployment as GKE Standard with OpenSearch from its
Helm chart, a HOT node pool on SSD disks and a WARM node pool on standard
disks, and GCS accessed with HMAC keys. Building it showed:

- A Google Cloud free trial allows 8 vCPUs at a time. Separate HOT and WARM
  nodes would use all of them, and need code to move WARM indices between
  nodes.
- The AWS SDK signs the `Accept-Encoding` header, and Google's front end
  rewrites it, so every request to GCS failed with `SignatureDoesNotMatch`.
- The ingest inbox is a disk that attaches to one node only, so a separate
  `loadgen` pod cannot write to it.
- Anyone in the group must be able to deploy to their own project.

## Decision

Deploy with plain Kubernetes manifests rendered by Kustomize
(`deploy/k8s/base`), on one `e2-standard-4` node, with one OpenSearch node
holding HOT and WARM:

- **OpenSearch.** One StatefulSet with security turned off, reachable only
  inside the cluster. HOT and WARM differ by index state (writable, or
  read-only and force-merged), as they do locally.
- **Object store.** GCS through its S3-compatible API, with an HMAC key for a
  service account that has Storage Object User on the bucket. The object
  store client leaves `Accept-Encoding` out of the signature.
- **Images.** Built by Cloud Build from the repository source
  (`make cloud-image-build`) and pulled from Artifact Registry.
- **Schema.** Each service runs the migrations in an init container; the
  migration tool's lock makes the parallel runs safe.
- **Load generation.** `loadgen` runs inside the ingest pod with
  `kubectl exec`.
- **Settings.** The project and region come from `.env`, and the secrets
  from `deploy/k8s/base/.env`; both are git-ignored. No project name is
  committed.

## Consequences

### Positive

- The whole stack fits in the free-trial limit and costs about $0.15 an hour.
- No Helm, and no code beyond the signature fix.
- The same manifests run on Docker Desktop's Kubernetes for a free rehearsal.

### Negative

- No physical HOT and WARM separation; WARM does not show cheaper disks.
- HMAC keys are long-lived secrets. Workload Identity would avoid them, but
  it needs Google's own storage client instead of the S3 API.
- The demo and failure-test scripts use Docker Compose, so on GKE the demo is
  run with the `kubectl` commands in the guide.

## Alternatives considered

| Option | Reason rejected |
| --- | --- |
| OpenSearch Helm chart with HOT and WARM node pools | Needs 8 vCPUs and index-allocation code; little benefit at demo scale |
| GKE Autopilot | No control over node pools or the privileged init container that sets `vm.max_map_count` |
| SeaweedFS inside the cluster | Another stateful service to run; GCS is cheaper and managed |
| Native GCS client with Workload Identity | A second storage client in Go and a different DuckDB setup, for no gain at this scale |
| Filestore volume shared by `loadgen` and `ingest` | About $200 a month |
