module github.com/harvester/ci-performance-benchmarks

go 1.26.0

require go.yaml.in/yaml/v4 v4.0.0-rc.6

// harvester/hvperf does not resolve (the repo is harvester/harvester-perf). CI
// overrides this with `go work init . ./hvperf` on the checked-out hvperfRef.
replace github.com/harvester/hvperf => github.com/pohanhuang/harvester-perf v0.0.0-20261230063301-4a816a70bb83
