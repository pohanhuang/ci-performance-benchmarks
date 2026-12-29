# ci-performance-benchmarks

Raw [hvperf](https://github.com/harvester/harvester-perf) benchmark results for Harvester,
pushed by the `benchmark` workflow in harvester-perf. Do not edit by hand.

## Layout

```
runs/<harvester-version>/<suite>/<YYYYMMDDTHHMMSSZ>-<run_id>/
  result.json   # `hvperf run <suite> -o json` output (missing if hvperf printed no valid JSON)
  meta.json     # how the run was made
```

Run directories are append-only: the workflow never changes an existing one.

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
| `exitCode` | hvperf exit code; 0 even when cases fail, read `result.json` for the outcome |

Compare runs only when `inventories`, `nodeCount` and `hvperfCommit` match.

## Running

`.github/workflows/benchmark.yml` (Actions > benchmark > Run workflow) installs Harvester on bare
metal through seeder, builds hvperf from harvester-perf (`hvperfRef`, repo from variable
`HVPERF_REPO`), runs the suites and commits the results here with `GITHUB_TOKEN`.

Setup:

- Self-hosted runner registered to this repo with Docker (BuildKit), `kubectl`, `jq`,
  `envsubst`, and network access to seeder, the ISO server and the installed cluster.
  Default labels `self-hosted, Linux, X64`; override with variable `RUNNER_LABELS` (JSON array).
- Secret `SEEDER_KUBECONFIG`: seeder management kubeconfig, file as is
  (`gh secret set SEEDER_KUBECONFIG < <file>`).
- Variable `TARGET_KUBECONFIG`: path on the runner to the installed cluster's kubeconfig.
