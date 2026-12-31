package plot

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"
)

// Decode the actual JS payload, not just an occurrence of a metric name in HTML.
func renderedFigures(t *testing.T, text string) []figure {
	t.Helper()
	_, s, ok := strings.Cut(text, "const figures = ")
	if !ok {
		t.Fatal("no figure payload")
	}
	var figs []figure
	if err := json.NewDecoder(strings.NewReader(s)).Decode(&figs); err != nil {
		t.Fatal(err)
	}
	return figs
}

func TestRenderAllSuiteCharts(t *testing.T) {
	runs := summaryRuns(t)
	cfg := &config.Config{Suites: []string{"node-capacity", "vm-density", "storage-kbench", "etcd-benchmark", "network-benchmark"}}
	// Deliberately present versions out of order.
	for _, r := range append([]results.Run(nil), runs...) {
		r.Version = "v1.10.0"
		runs = append(runs, r)
		r.Version = "v1.7.3"
		runs = append(runs, r)
	}
	out := t.TempDir()
	if err := Render(cfg, runs, out); err != nil {
		t.Fatal(err)
	}
	for _, suite := range cfg.Suites {
		t.Run(suite, func(t *testing.T) {
			p := filepath.Join(out, suite, "index.html")
			text := read(t, p)
			figs := renderedFigures(t, text)
			if len(figs) == 0 {
				t.Fatalf("%s has no charts", suite)
			}
			ids := map[string]bool{}
			for _, f := range figs {
				if ids[f.ID] {
					t.Fatalf("duplicate chart ID %s", f.ID)
				}
				ids[f.ID] = true
				axis := f.Layout["xaxis"].(map[string]any)
				if !reflect.DeepEqual(axis["categoryarray"], []any{"v1.7.3", "v1.8.3", "v1.10.0"}) {
					t.Fatalf("wrong x order: %v", axis)
				}
				if len(f.Data) == 0 {
					t.Fatal("no traces")
				}
				for _, tr := range f.Data {
					if len(tr.X) != 3 || len(tr.Y) != 3 {
						t.Fatalf("missing chart points: %+v", tr)
					}
				}
			}
			// Same inputs must produce byte-identical output, despite map iteration.
			before, _ := os.ReadFile(p)
			if err := Render(cfg, runs, out); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(p)
			if string(before) != string(after) {
				t.Fatal("nondeterministic page")
			}
		})
	}
}

func TestRenderedChartInteraction(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to execute the emitted JavaScript")
	}
	out := t.TempDir()
	runs := append(summaryRuns(t), loadTestRuns(t)...)
	cfg := &config.Config{Suites: []string{"node-capacity", "system-footprint", "vm-density", "storage-kbench", "etcd-benchmark", "network-benchmark"}}
	if err := Render(cfg, runs, out); err != nil {
		t.Fatal(err)
	}
	for _, suite := range cfg.Suites {
		t.Run(suite, func(t *testing.T) {
			b, err := exec.Command(node, "testdata/check-page.cjs", filepath.Join(out, suite, "index.html")).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, b)
			}
			t.Log(strings.TrimSpace(string(b)))
		})
	}
}

func TestRenderCaseDiagnostics(t *testing.T) {
	r := results.Run{Version: "v1.7.3", Suite: "vm-density", Result: []suites.SuiteResult{{Results: []*suites.CaseResult{
		{CaseName: "vmi-warmup", State: suites.CaseResultStateErrored, Err: `VM <warmup> not found`, CmdResults: []*suites.CmdResult{nil, {Err: "exec failed"}}, MetricResults: []*suites.MetricResult{nil, {Err: "query failed", Warnings: []string{"partial response"}}}, CapacityResults: []*suites.CapacityResult{nil, {CleanupErr: "cleanup failed"}}},
	}}}}
	out := t.TempDir()
	if err := Render(&config.Config{Suites: []string{"vm-density"}}, []results.Run{r}, out); err != nil {
		t.Fatal(err)
	}
	text := read(t, filepath.Join(out, "vm-density", "index.html"))
	for _, want := range []string{"VM &lt;warmup&gt; not found", "vmi-warmup", "exec failed", "query failed", "partial response", "cleanup failed", "not recorded", "No plottable measurements"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing explanation %q", want)
		}
	}
	if strings.Contains(text, `VM <warmup>`) {
		t.Error("unescaped error HTML")
	}
	if len(renderedFigures(t, text)) != 0 {
		t.Error("failed case has chart data")
	}
}

// Failed intermediate releases must break a line rather than imply a measured
// trend through an unmeasured version.
func TestFiguresWithoutFiniteMeasurements(t *testing.T) {
	for _, series := range [][]Series{
		FootprintSeries(nil),
		{{Metric: "bad", Traces: []Trace{{Name: "bad", Points: map[string]float64{"v1.8.3": math.NaN()}}}}},
	} {
		if got := figures(series, []string{"v1.8.3"}, map[string]results.Run{}); len(got) != 0 {
			t.Errorf("empty/non-finite charts emitted: %d", len(got))
		}
	}
}

func TestFiguresMissingReleaseGap(t *testing.T) {
	versions := []string{"v1.7.3", "v1.8.3", "v1.10.0"}
	data := map[string]results.Run{}
	for _, v := range versions {
		data[v] = results.Run{Version: v}
	}
	f := figures([]Series{{Metric: "latency", Title: "Latency", Unit: "ms", Traces: []Trace{{Name: "p99", Visible: true, Points: map[string]float64{"v1.7.3": 2, "v1.10.0": 4}}}}}, versions, data)
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"y":[2,null,4]`) {
		t.Fatalf("missing release not represented as null: %s", b)
	}
}
