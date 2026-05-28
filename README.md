# rollouts-plugin-gcp-metrics

An [argo-rollouts](https://github.com/argoproj/argo-rollouts) metric provider plugin that evaluates [Google Cloud Monitoring](https://cloud.google.com/monitoring/docs) metrics for `AnalysisRun`s.

Two query modes are supported (exactly one per metric):

- **PromQL** — uses Cloud Monitoring's [PromQL-compatible HTTP frontend](https://cloud.google.com/stackdriver/docs/managed-prometheus/query) at `monitoring.googleapis.com/v1/projects/{project}/location/global/prometheus`.
- **Filter + Aggregation** — uses [`projects.timeSeries.list`](https://cloud.google.com/monitoring/api/ref_v3/rest/v3/projects.timeSeries/list) via the official Cloud Monitoring gRPC SDK.

Auth is **Application Default Credentials**, resolved transparently on GKE via Workload Identity.

## Install

### 1. Build or download the binary

Released binaries are available as cross-compiled archives:

```
rollouts-plugin-gcp-metrics-linux-amd64
rollouts-plugin-gcp-metrics-linux-arm64
rollouts-plugin-gcp-metrics-darwin-amd64
rollouts-plugin-gcp-metrics-darwin-arm64
```

Or build locally:

```sh
make release    # cross-compiles all four targets
make build      # current-platform binary, named rollouts-plugin-gcp-metrics
```

### 2. Make the binary available to the controller

The argo-rollouts controller loads plugins listed in the `argo-rollouts-config` ConfigMap. Either:

- **HTTP(S) download** — host the binary somewhere reachable by the controller and reference it via URL (with an optional SHA256).
- **Sidecar/init container** — bake or mount the binary into a path the controller can `exec`.

### 3. Register the plugin in the controller ConfigMap

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: argo-rollouts-config
  namespace: argo-rollouts
data:
  metricProviderPlugins: |-
    - name: "argoproj-labs/gcp-metric-plugin"
      location: "https://example.com/path/to/rollouts-plugin-gcp-metrics-linux-amd64"
      # sha256: "..."  # optional
```

### 4. Grant Cloud Monitoring read access

Use Workload Identity to bind the controller's KSA to a GSA with `roles/monitoring.viewer`:

```sh
GSA=argo-rollouts@my-project.iam.gserviceaccount.com

gcloud iam service-accounts create argo-rollouts --project=my-project
gcloud projects add-iam-policy-binding my-project \
  --member="serviceAccount:$GSA" --role=roles/monitoring.viewer

GKE_PROJECT=my-gke-project
gcloud iam service-accounts add-iam-policy-binding $GSA \
  --role=roles/iam.workloadIdentityUser \
  --member="serviceAccount:$GKE_PROJECT.svc.id.goog[argo-rollouts/argo-rollouts]"

kubectl -n argo-rollouts annotate sa argo-rollouts \
  iam.gke.io/gcp-service-account=$GSA --overwrite
```

The target (queried) project and the GKE (controller) project can differ.

## Usage

### PromQL example

```yaml
apiVersion: argoproj.io/v1alpha1
kind: AnalysisTemplate
metadata:
  name: gcp-promql-success-rate
spec:
  args:
    - name: service-name
  metrics:
    - name: success-rate
      interval: 1m
      count: 5
      failureLimit: 2
      successCondition: all(result[0], # >= 0.95)
      provider:
        plugin:
          argoproj-labs/gcp-metric-plugin:
            project: my-project
            interval: 5m
            query: |
              sum(rate(istio_requests_total{
                destination_service_name="{{args.service-name}}",
                response_code!~"5.."
              }[1m]))
              /
              sum(rate(istio_requests_total{
                destination_service_name="{{args.service-name}}"
              }[1m]))
```

### Filter + Aggregation example

```yaml
apiVersion: argoproj.io/v1alpha1
kind: AnalysisTemplate
metadata:
  name: gcp-filter-cpu-utilization
spec:
  metrics:
    - name: cpu-utilization
      interval: 1m
      count: 5
      successCondition: result[0][len(result[0])-1] < 0.8
      provider:
        plugin:
          argoproj-labs/gcp-metric-plugin:
            project: my-project
            interval: 5m
            filter: |
              metric.type="compute.googleapis.com/instance/cpu/utilization"
            aggregation:
              alignmentPeriod: 60s
              perSeriesAligner: ALIGN_MEAN
              crossSeriesReducer: REDUCE_MEAN
              groupByFields:
                - resource.label.zone
```

## Config reference

| Field | Type | Required | Default | Description |
|---|---|---|---|---|
| `project` | string | yes | — | GCP project ID to query. |
| `interval` | duration | no | `5m` | Lookback window. Go duration string. |
| `query` | string | one of | — | PromQL query. Mutually exclusive with `filter`. |
| `filter` | string | one of | — | Cloud Monitoring filter expression. Mutually exclusive with `query`. |
| `aggregation` | object | no | — | Aggregation spec (filter mode only). |
| `aggregation.alignmentPeriod` | duration | no | — | Alignment period. |
| `aggregation.perSeriesAligner` | enum | no | — | `ALIGN_NONE`, `ALIGN_MEAN`, `ALIGN_RATE`, etc. |
| `aggregation.crossSeriesReducer` | enum | no | — | `REDUCE_NONE`, `REDUCE_MEAN`, `REDUCE_SUM`, etc. |
| `aggregation.groupByFields` | []string | no | — | Series grouping fields. |
| `timeout` | int (seconds) | no | `30` | API call deadline. `0` cancels immediately (useful for tests). Negative is rejected. |

## Result shape

Both modes return a series-of-series rendered as a JSON-like string in `measurement.Value`:

```
[[0.94,0.96,0.95],[0.92]]
```

The outer array preserves per-series identity (one inner array per time series). For multi-series queries this lets conditions reference individual series — e.g. `all(result[0], # >= 0.95)` for "every point in series 0 is at least 0.95".

Single-series queries collapse naturally to `[[v1, v2, ...]]`; `result[0][len(result[0])-1]` reads the latest point.

## Surfaced metadata

On every measurement:

| Key | When | Description |
|---|---|---|
| `ResolvedGCPQuery` | query mode | PromQL after template arg substitution. |
| `ResolvedGCPFilter` | filter mode | Filter after template arg substitution. |
| `warnings` | either | PromQL warnings or `ListTimeSeries.executionErrors`, comma-separated, quoted. |

## Development

```sh
make build      # build the plugin binary
make test       # run unit tests (no GCP access required — mock-based)
make tidy       # go mod tidy
```

Tests are mock-based and don't require GCP credentials. `TestNewGCPAPIClientErrorsWithoutCreds` deliberately points ADC at a non-existent keyfile to verify error propagation.
