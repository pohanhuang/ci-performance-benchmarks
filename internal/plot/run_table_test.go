package plot

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"
)

func TestCombinedRunTable(t *testing.T) {
	runs := summaryRuns(t)
	out := t.TempDir()
	if err := Render(&config.Config{Suites: []string{"system-footprint", "vm-density"}}, append(runs, loadTestRuns(t)...), out); err != nil {
		t.Fatal(err)
	}
	text := read(t, filepath.Join(out, "system-footprint", "index.html"))
	if n := strings.Count(text, "<table>"); n != 1 {
		t.Fatalf("got %d tables; metadata and case outcomes must share one row", n)
	}
	for _, header := range []string{"Run at (UTC)", "Result", "CI logs", "Raw result", "per-namespace resource usage"} {
		if !strings.Contains(text, "<th>"+header+"</th>") {
			t.Errorf("missing header %q", header)
		}
	}
	rows := regexp.MustCompile(`<tr><td>[^<]+</td>[^\n]*</tr>`).FindAllString(text, -1)
	if len(rows) != 3 {
		t.Fatalf("got %d version rows", len(rows))
	}
	for _, row := range rows {
		for _, want := range []string{"hp-43", "4a816a7", `class="PASS">PASS`, "system-footprint/result.json", "2026-", "logs</a>"} {
			if !strings.Contains(row, want) {
				t.Errorf("version row missing %q: %s", want, row)
			}
		}
	}
	if !strings.Contains(text, "not a performance score") {
		t.Error("PASS meaning not explained")
	}
}

func TestRunResultSummary(t *testing.T) {
	tests := []struct {
		name     string
		states   []suites.CaseResultState
		suiteErr string
		exit     int
		missing  bool
		want     string
	}{
		{name: "all passed", states: []suites.CaseResultState{"PASS", "PASS"}, want: "PASS"},
		{name: "monitoring skipped", states: []suites.CaseResultState{"PASS", "SKIP"}, want: "PARTIAL"},
		{name: "all skipped", states: []suites.CaseResultState{"SKIP"}, want: "SKIP"},
		{name: "case error", states: []suites.CaseResultState{"PASS", "ERROR"}, want: "ERROR"},
		{name: "suite error", states: []suites.CaseResultState{"PASS"}, suiteErr: "cleanup failed", want: "ERROR"},
		{name: "process error", states: []suites.CaseResultState{"PASS"}, exit: 1, want: "ERROR"},
		{name: "missing output", missing: true, want: "NO RESULT"},
		{name: "unknown state", states: []suites.CaseResultState{"PASS", "UNKNOWN"}, want: "UNKNOWN"},
		{name: "empty state", states: []suites.CaseResultState{""}, want: "UNKNOWN"},
		{name: "no cases", want: "UNKNOWN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := results.Run{Version: "v1.8.3", Suite: "vm-density", Meta: results.Meta{ExitCode: tt.exit, StartedAt: time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)}, Result: []suites.SuiteResult{{Err: tt.suiteErr}}}
			for i, state := range tt.states {
				r.Result[0].Results = append(r.Result[0].Results, &suites.CaseResult{CaseName: string(rune('a' + i)), State: state})
			}
			if tt.missing {
				r.Result = nil
			}
			out := t.TempDir()
			if err := Render(&config.Config{Suites: []string{"vm-density"}}, []results.Run{r}, out); err != nil {
				t.Fatal(err)
			}
			text := read(t, filepath.Join(out, "vm-density", "index.html"))
			// The summary cell is separate from individual case states.
			want := `<td class="result ` + tt.want + `">` + tt.want + `</td>`
			if !strings.Contains(text, want) {
				t.Errorf("missing overall summary %s", tt.want)
			}
		})
	}
}
