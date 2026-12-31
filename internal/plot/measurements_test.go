package plot

import (
	"math"
	"strings"
	"testing"

	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"
	"github.com/prometheus/common/model"
)

func summaryRuns(t *testing.T) []results.Run {
	t.Helper()
	runs, err := results.LoadRuns("testdata/all-suites")
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

func point(t *testing.T, ss []Series, metric, trace, version string) float64 {
	t.Helper()
	for _, s := range ss {
		if s.Metric == metric {
			for _, tr := range s.Traces {
				if tr.Name == trace {
					if v, ok := tr.Points[version]; ok {
						return v
					}
				}
			}
		}
	}
	t.Fatalf("missing point %q / %q / %q", metric, trace, version)
	return 0
}

// Removing an adapter, selecting the wrong units, or merging distinct workloads
// must fail these assertions against values taken from real hvperf output.
func TestSuiteSeriesSummaries(t *testing.T) {
	runs := summaryRuns(t)
	tests := []struct {
		suite, metric, trace string
		want                 float64
	}{
		{"node-capacity", "node os info / cpu.capacity", "total", 48},
		{"node-capacity", "node os info / memory.capacity", "total", 131841592 * 1024},
		{"vm-density", "vmi-create / capacity", "virtualmachineinstances.kubevirt.io", 100},
		{"storage-kbench", "kbench pod pvc / rand-read-iops / read", "iops", 8768.952648},
		{"storage-kbench", "kbench pod pvc / rand-read-lat / read.clat_ns.percentile", "99.000000", 1335296},
		{"etcd-benchmark", "etcd benchmark (serial) / PUT", "Perc50", 1.5844},
		{"etcd-benchmark", "etcd benchmark (serial) / RANGE (l)", "Perc50", .5565},
		{"etcd-benchmark", "etcd benchmark (serial) / RANGE (s)", "Perc50", .5024},
		{"etcd-benchmark", "etcd check perf / check perf", "Throughput", 151},
		{"network-benchmark", "netperf TCP_STREAM / netperf", "THROUGHPUT", 690.07},
		{"network-benchmark", "iperf3 TCP_STREAM / end.sum_received", "bits_per_second", 772858869.120613},
		{"network-benchmark", "iperf3 UDP_STREAM / end.sum_received", "lost_percent", .0781581990261368},
	}
	for _, tt := range tests {
		t.Run(tt.suite+"/"+tt.metric+"/"+tt.trace, func(t *testing.T) {
			got := point(t, SuiteSeries(runs, tt.suite), tt.metric, tt.trace, "v1.8.3")
			if math.Abs(got-tt.want) > 1e-9*math.Max(1, math.Abs(tt.want)) {
				t.Fatalf("got %v want %v", got, tt.want)
			}
		})
	}
}

func TestPrometheusSeriesIdentityAndGaps(t *testing.T) {
	sample := func(value float64, ns string) *model.Sample {
		return &model.Sample{Metric: model.Metric{"namespace": model.LabelValue(ns)}, Value: model.SampleValue(value)}
	}
	run := func(v, window, pvc string, state suites.CaseResultState) results.Run {
		return results.Run{Version: v, Suite: "storage-kbench", Result: []suites.SuiteResult{{Results: []*suites.CaseResult{{CaseName: "monitoring", State: state, MetricResults: []*suites.MetricResult{
			{Query: "sum(cpu_usage{pvc='" + pvc + "'}[" + window + "]) by (namespace)", Samples: model.Vector{sample(2, "system"), sample(3, "apps"), sample(math.NaN(), "bad")}},
			{Query: "histogram_quantile(0.99, rate(latency_seconds_bucket[" + window + "]))", Samples: model.Vector{sample(2, ""), sample(4, "")}},
		}}}}}}
	}
	runs := []results.Run{run("v1.8.3", "263s", "run-a", suites.CaseResultStatePassed), run("v1.9.0", "289s", "run-b", suites.CaseResultStatePassed), run("v1.10.0", "300s", "run-c", suites.CaseResultStateErrored)}
	ss := SuiteSeries(runs, "storage-kbench")
	if len(ss) != 2 {
		t.Fatalf("got %d charts, want 2 stable query identities", len(ss))
	}
	for _, s := range ss {
		tr := s.Traces[0]
		want := 5.0
		if strings.Contains(s.Metric, "histogram_quantile") {
			want = 3
			if !strings.Contains(s.Title, "mean") {
				t.Error("multi-sample quantile reduction must be labeled mean")
			}
		}
		for _, v := range []string{"v1.8.3", "v1.9.0"} {
			if tr.Points[v] != want {
				t.Errorf("%s %s got %v want %v", s.Metric, v, tr.Points[v], want)
			}
		}
		for _, tr := range s.Traces {
			if _, ok := tr.Points["v1.10.0"]; ok {
				t.Error("failed case plotted")
			}
			for _, p := range tr.Points {
				if math.IsNaN(p) || math.IsInf(p, 0) {
					t.Error("non-finite sample plotted")
				}
			}
		}
	}
}

func TestCapacitySaturationIsAMeasurement(t *testing.T) {
	r := results.Run{Version: "v1.8.3", Suite: "vm-density", Result: []suites.SuiteResult{{Results: []*suites.CaseResult{{CaseName: "ramp", State: suites.CaseResultStatePassed, CapacityResults: []*suites.CapacityResult{{Resource: "vmi", Max: 50, Err: "Insufficient memory"}}}}}}}
	if got := point(t, SuiteSeries([]results.Run{r}, "vm-density"), "ramp / capacity", "vmi", "v1.8.3"); got != 50 {
		t.Fatalf("got %v", got)
	}
}

func TestPrometheusSampleCountDoesNotSplitSeries(t *testing.T) {
	runs := []results.Run{}
	for i, v := range []string{"v1.8.3", "v1.9.0"} {
		vector := model.Vector{&model.Sample{Value: 2}}
		if i == 1 {
			vector = append(vector, &model.Sample{Value: 4})
		}
		runs = append(runs, results.Run{Version: v, Suite: "etcd-benchmark", Result: []suites.SuiteResult{{Results: []*suites.CaseResult{{CaseName: "latency", State: suites.CaseResultStatePassed, MetricResults: []*suites.MetricResult{{Query: "histogram_quantile(0.99, rate(latency_seconds_bucket[263s]))", Samples: vector}}}}}}})
	}
	ss := SuiteSeries(runs, "etcd-benchmark")
	if len(ss) != 1 {
		t.Fatalf("sample count split chart into %d", len(ss))
	}
	if got := ss[0].Traces[0].Points; got["v1.8.3"] != 2 || got["v1.9.0"] != 3 {
		t.Fatalf("means: %v", got)
	}
}

func TestSummaryUnits(t *testing.T) {
	runs := summaryRuns(t)
	tests := []struct{ suite, metric, trace, unit string }{
		{"storage-kbench", "kbench pod pvc / rand-read-iops / read", "bw_bytes", "bytes/s"},
		{"storage-kbench", "kbench pod pvc / rand-read-lat / read.clat_ns.percentile", "99.000000", "ns"},
		{"network-benchmark", "netperf TCP_STREAM / netperf", "THROUGHPUT", "10^6bits/s"},
		{"network-benchmark", "netperf TCP_RR / netperf", "P99_LATENCY", "µs"},
		{"network-benchmark", "iperf3 UDP_STREAM / end.sum_received", "lost_percent", "%"},
		{"etcd-benchmark", "etcd benchmark (serial) / PUT", "Perc99", "ms"},
	}
	for _, tt := range tests {
		found := false
		for _, s := range SuiteSeries(runs, tt.suite) {
			if s.Metric != tt.metric {
				continue
			}
			for _, tr := range s.Traces {
				if tr.Name == tt.trace {
					found = true
					if s.Unit != tt.unit {
						t.Errorf("%s/%s unit %q want %q", tt.metric, tt.trace, s.Unit, tt.unit)
					}
				}
			}
		}
		if !found {
			t.Errorf("missing %s/%s", tt.metric, tt.trace)
		}
	}
}

func TestSuiteSeriesRejectsInvalidMeasurements(t *testing.T) {
	runs := []results.Run{{Version: "v1.8.3", Suite: "network-benchmark", Result: []suites.SuiteResult{{Results: []*suites.CaseResult{
		nil,
		{CaseName: "netperf TCP_STREAM", State: suites.CaseResultStatePassed, CmdResults: []*suites.CmdResult{nil, {Stdout: "THROUGHPUT=NaN\nLOCAL_SEND_CALLS=broken\nLOCAL_TRANSPORT_RETRANS=-1\n"}}},
		{CaseName: "iperf3 TCP_STREAM", State: suites.CaseResultStatePassed, CmdResults: []*suites.CmdResult{{Stdout: `{"end":{"sum_received":{"bits_per_second":123}}}`, Err: "command failed"}, {Stdout: "not json"}}},
	}}}}}
	if got := SuiteSeries(runs, "network-benchmark"); len(got) != 0 {
		t.Fatalf("invalid data plotted: %+v", got)
	}
}
