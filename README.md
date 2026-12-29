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
