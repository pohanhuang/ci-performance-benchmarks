# ci-performance-benchmarks

Benchmark CI for Harvester with [hvperf](https://github.com/harvester/harvester-perf). This repo:

1. **runs** the benchmarks (`.github/workflows/benchmark.yml` + `cmd/runner`),
2. **plots** them as static Plotly pages served by GitHub Pages (`.github/workflows/report.yml` +
   `cmd/plotter`),
3. **stores** the raw results (`results/`) and the pages (`release/`).

`results/` and `release/` are written by the workflows. Do not edit them by hand. Everything else
(`config.yaml`, `cmd/`, `internal/`, workflows) is normal code.

## Layout

```
config.yaml                                  suites to run (in order) and the cooldown between them
results/release/<version>/<suite>/
  result.json   # `hvperf run <suite> -o json` output (missing if hvperf printed no valid JSON)
  meta.json     # how the run was made
release/<suite>/index.html                   one page per suite (generated)
release/index.html, index.html               redirects to the first suite page
cmd/runner, internal/runner                  runs the benchmark, writes results/
internal/cluster                             seeder cluster: preflight, create, wait, kubeconfig, monitoring, delete
cmd/plotter, internal/plot                   renders release/ from results/
internal/config, internal/results            config.yaml and the results layout, shared by both
```

A new run of a version replaces that version's suite directories, even when the run failed. Git
history keeps the old ones.

## config.yaml

| Key | Meaning |
| --- | --- |
| `cooldown` | Sleep between suites, a Go duration (default `300s`), so metrics settle |
| `suites` | hvperf suites, in run order. The plotter lists only these |

A dispatch runs the suites that are both checked and in `config.yaml`. A checked suite that is not in
`config.yaml` is skipped with a warning.

## meta.json

| Key | Meaning |
| --- | --- |
| `harvesterVersion` | Harvester version installed |
| `imageURL` | ISO base URL |
| `hvperfCommit` | harvester-perf commit that built hvperf |
| `suite` | hvperf suite |
| `cluster` | seeder `Cluster` name (`hvperf-<run_id>`) |
| `inventories` | seeder inventories (hardware) used |
| `nodeCount` | cluster node count |
| `runURL` | GitHub Actions run |
| `startedAt`, `finishedAt` | suite start and end (UTC) |
| `exitCode` | hvperf exit code: 0 even when cases fail (read `result.json` for the outcome); -1 when hvperf did not start because its namespace was still being deleted |

Lines are not split by machine. Each page lists the server (inventory, nodes) and the hvperf commit
for every version.

## Charts

Every suite has cross-version charts, with the X axis in ascending semantic-version order
(`v1.7.3`, `v1.8.2`, ..., `v1.10.0`), not execution order. Open a measurement to draw its chart;
large fio reports load charts on demand rather than initializing hundreds at once. Points link to
the benchmark run. Namespace details on resource-usage charts can be enabled in the legend.

| Suite | Measurements |
| --- | --- |
| `node-capacity` | CPU, memory, ephemeral storage and pod quantities from node resources |
| `system-footprint` | All eight resource usage/request, host-memory and allocatable-resource metrics |
| `vm-density` | Confirmed capacity, resource usage, component memory statistics and VM startup quantiles |
| `storage-kbench` | All numeric fio job and disk-utilization summaries (including latency percentiles), plus Longhorn Prometheus queries |
| `etcd-benchmark` | Database sizes, endpoint health latency, perfdash percentiles by operation/concurrency/consistency, check-perf results and any available Prometheus queries |
| `network-benchmark` | Netperf throughput, latency and counters; iperf3 final throughput, loss, jitter, RTT, CPU and other numeric summaries |

Failed/skipped cases and non-finite or absent measurements are gaps, never zero-valued results.
The combined Runs table shows server metadata, Run at (UTC), overall Result, individual case
statuses, raw result.json, CI logs and diagnostic notes in one row per version. It includes nested
errors, cleanup errors and query warnings; `-` means a case was not recorded in that run. A capacity
ramp's stopping reason does not invalidate its confirmed maximum.

`PASS` means hvperf reported no execution/check errors, not that performance beat another release.
The overall Result is `ERROR` for a failed case/suite/process, `PARTIAL` for a mix of passed and
skipped cases, `SKIP` when all cases were skipped, `UNKNOWN` without definitive case outcomes,
and `NO RESULT` without usable output.

Additive Prometheus resource queries are summed; other sample vectors use an explicitly labeled
mean. Repeated command summaries are averaged across nodes/results, without combining different
fio jobs or etcd consistency modes. Run-specific elapsed windows, PVC names and selected-system-
namespace sets are normalized for query identity; original queries stay in `result.json`.

Charts cover measurements, not command settings, timestamps, identifiers, per-second iperf interval
histories or textual disk inventories. These remain available in the raw results. Unsupported
netperf counters (`-1`) are omitted.

## Running

**benchmark** (Actions > benchmark > Run workflow) builds hvperf from harvester-perf (`hvperfRef`,
repo from variable `HVPERF_REPO`) and runs `cmd/runner`, which does the whole benchmark in Go:

1. Preflight: the selected suites are in `config.yaml`, the ISO exists, the inventory is free. This
   runs before the hvperf build, so bad input fails in seconds.
2. Creates the seeder `Cluster`, waits for `clusterRunning` and `deploy/harvester`, and builds the
   cluster's admin kubeconfig from the RKE2 bootstrap CAs (seeder does not store one).
3. Enables the `rancher-monitoring` add-on and waits for Prometheus plus a 5 min warmup.
4. Runs the suites one `hvperf run` at a time. Between suites it sleeps the cooldown and waits while
   hvperf's namespace is still being deleted.
5. Deletes the `Cluster` on every path, unless `keep-cluster`.

The workflow then commits `results/` with `GITHUB_TOKEN`, and runs `runner --delete-only` as a
safety net in case the runner was killed.

The same runner works locally. Pass `--seeder-kubeconfig` to provision a cluster, or leave it out to
run on an existing cluster given by `--kubeconfig`. See `go run ./cmd/runner -h`.

**report** runs after every benchmark run, or by hand. It renders `release/` and commits it. If it
fails, only that workflow fails; rerun it by hand.

Setup:

- Self-hosted runner registered to this repo, with Docker (BuildKit) to build hvperf and network
  access to seeder, the ISO server and the installed cluster. Go is installed by `actions/setup-go`. Default labels are `self-hosted, Linux, X64`; override them with variable
  `RUNNER_LABELS` (a JSON array).
- Secret `SEEDER_KUBECONFIG`: the seeder management kubeconfig, file as is
  (`gh secret set SEEDER_KUBECONFIG < <file>`).
- Pages: Settings > Pages > Deploy from branch `main`, folder `/`.

## Development

The Go code imports hvperf's result types (`github.com/harvester/hvperf/pkg/suites`) as a library.
That module path does not resolve, so `go.mod` replaces it with a pinned `pohanhuang/harvester-perf`
commit for local builds. CI uses `go work init . ./hvperf` on the harvester-perf checkout instead,
so the reader always matches the hvperf that wrote the results. `go.work` is gitignored.

```sh
go vet ./... && go test ./...
go run ./cmd/plotter --results internal/plot/testdata/results --out /tmp/release   # preview pages
```
