package plot

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
)

// One small row per version: what ran, when, on which machine, and its CI log.
// Case PASS/SKIP columns are gone; errors appear only in a Note column.
func TestRunTable(t *testing.T) {
	out := t.TempDir()
	if err := Render(&config.Config{Suites: []string{"system-footprint", "vm-density"}}, append(summaryRuns(t), loadTestRuns(t)...), out); err != nil {
		t.Fatal(err)
	}
	header := regexp.MustCompile(`<tr>(<th>[^<]*</th>)+</tr>`)
	text := read(t, filepath.Join(out, "system-footprint", "index.html"))
	if n := strings.Count(text, "<table>"); n != 1 {
		t.Fatalf("got %d tables", n)
	}
	if got, want := header.FindString(text), "<tr><th>Version</th><th>Run at (UTC)</th><th>hvperf</th><th>Inventory</th><th>CI log</th></tr>"; got != want {
		t.Fatalf("header\n got %s\nwant %s", got, want)
	}
	rows := regexp.MustCompile(`<tr><td>[^\n]*</tr>`).FindAllString(text, -1)
	if len(rows) != 3 {
		t.Fatalf("got %d version rows", len(rows))
	}
	for _, row := range rows {
		for _, want := range []string{"2026-", "4a816a7", "hp-43", ">log</a>"} {
			if !strings.Contains(row, want) {
				t.Errorf("row missing %q: %s", want, row)
			}
		}
	}
	for _, gone := range []string{"PASS", "result.json", "<th>Nodes</th>", "<th>Result</th>"} {
		if strings.Contains(text, gone) {
			t.Errorf("table still shows %q", gone)
		}
	}

	// A version with an error gets the Note column, with the error text.
	vd := read(t, filepath.Join(out, "vm-density", "index.html"))
	if !strings.Contains(header.FindString(vd), "<th>CI log</th><th>Note</th>") {
		t.Errorf("vm-density lacks Note column: %s", header.FindString(vd))
	}
	if !strings.Contains(vd, "being deleted") {
		t.Error("vm-density error text hidden")
	}
}

// Long notes keep the table small; the full text stays in the cell's tooltip.
func TestShortNote(t *testing.T) {
	long := strings.Repeat("x", 130)
	if got, want := shortNote("a: short\nb: "+long), "a: short\nb: "+strings.Repeat("x", 117)+"…"; got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := shortNote("ünïcödé " + strings.Repeat("é", 200)); len([]rune(got)) != 121 {
		t.Fatalf("not cut on runes: %d", len([]rune(got)))
	}
}
