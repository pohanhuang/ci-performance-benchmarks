package plot

import (
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
	"github.com/harvester/ci-performance-benchmarks/internal/results"
)

//go:embed page.html.tmpl
var pageTmpl string

var page = template.Must(template.New("page").Parse(pageTmpl))

type pageData struct {
	Suite    string
	Suites   []string // config suites that have runs (sidebar)
	Status   []statusRow
	HasNotes bool // show the Note column only when some run needs one
	Figures  []figure
}

type statusRow struct {
	Version, RunAt, Commit, Inventories, RunURL, Note, Short string
}

// figure is a Plotly figure; html/template JSON-encodes it in the script.
type figure struct {
	Title  string         `json:"-"`
	Metric string         `json:"metric"`
	ID     string         `json:"id"`
	Data   []plotlyTrace  `json:"data"`
	Layout map[string]any `json:"layout"`
}

type plotlyTrace struct {
	X             []string   `json:"x"`
	Y             []*float64 `json:"y"`
	Name          string     `json:"name"`
	Type          string     `json:"type"`
	Mode          string     `json:"mode"`
	Visible       any        `json:"visible"` // true or "legendonly"
	CustomData    []string   `json:"customdata"`
	HoverText     []string   `json:"hovertext"`
	HoverTemplate string     `json:"hovertemplate"`
}

// Render writes <outDir>/<suite>/index.html for every config suite that has runs,
// and <outDir>/index.html, which redirects to the first of them.
func Render(cfg *config.Config, runs []results.Run, outDir string) error {
	bySuite := map[string]map[string]results.Run{} // suite -> version -> run
	for _, r := range runs {
		if bySuite[r.Suite] == nil {
			bySuite[r.Suite] = map[string]results.Run{}
		}
		bySuite[r.Suite][r.Version] = r
	}
	var present []string
	for _, s := range cfg.Suites {
		if len(bySuite[s]) > 0 {
			present = append(present, s)
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, s := range present {
		if err := renderSuite(outDir, s, present, bySuite[s], runs); err != nil {
			return fmt.Errorf("render %s: %w", s, err)
		}
	}
	index := "<!doctype html><title>hvperf</title><p>No results yet.</p>\n"
	if len(present) > 0 {
		index = fmt.Sprintf("<!doctype html><meta http-equiv=\"refresh\" content=\"0; url=%s/\"><title>hvperf</title>\n", present[0])
	}
	return os.WriteFile(filepath.Join(outDir, "index.html"), []byte(index), 0o644)
}

func renderSuite(outDir, suite string, sidebar []string, byVersion map[string]results.Run, all []results.Run) error {
	versions := make([]string, 0, len(byVersion))
	for v := range byVersion {
		versions = append(versions, v)
	}
	SortVersions(versions)

	d := pageData{Suite: suite, Suites: sidebar}
	for _, v := range versions {
		r := byVersion[v]
		row := statusRow{
			Version: v, RunAt: r.Meta.StartedAt.UTC().Format("2006-01-02 15:04"),
			Commit: short(r.Meta.HvperfCommit), Inventories: strings.Join(r.Meta.Inventories, ", "), RunURL: r.Meta.RunURL,
		}
		var notes []string
		if r.Meta.ExitCode != 0 {
			notes = append(notes, fmt.Sprintf("hvperf exited with code %d", r.Meta.ExitCode))
		}
		if r.Result == nil {
			notes = append(notes, "no result.json")
		}
		for _, sr := range r.Result {
			if sr.Err != "" {
				notes = append(notes, sr.Err)
			}
			for _, c := range sr.Results {
				if c != nil {
					notes = append(notes, caseNotes(c)...)
				}
			}
		}
		row.Note = strings.Join(notes, "\n")
		row.Short = shortNote(row.Note)
		d.HasNotes = d.HasNotes || row.Note != ""
		d.Status = append(d.Status, row)
	}
	d.Figures = figures(SuiteSeries(all, suite), versions, byVersion)

	dir := filepath.Join(outDir, suite)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, "index.html"))
	if err != nil {
		return err
	}
	if err := page.Execute(f, d); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func figures(series []Series, versions []string, byVersion map[string]results.Run) []figure {
	var out []figure
	for _, s := range series {
		hasPoint := false
		for _, t := range s.Traces {
			for _, v := range versions {
				if y, ok := t.Points[v]; ok && !math.IsNaN(y) && !math.IsInf(y, 0) {
					hasPoint = true
				}
			}
		}
		if !hasPoint {
			continue
		}
		title := s.Title
		if s.Unit != "" {
			title += " (" + s.Unit + ")"
		}
		fig := figure{ID: fmt.Sprintf("chart-%d", len(out)), Metric: s.Metric, Title: title, Layout: map[string]any{
			"title": map[string]any{"text": title, "x": 0, "xanchor": "left"},
			"xaxis": map[string]any{"type": "category", "categoryorder": "array", "categoryarray": versions},
			// plain numbers ("10,024", "1.5"), not SI suffixes like "135G"
			"yaxis":  map[string]any{"title": map[string]any{"text": s.Unit}, "rangemode": "tozero", "exponentformat": "none", "separatethousands": true},
			"margin": map[string]any{"t": 40},
		}}
		for _, t := range s.Traces {
			pt := plotlyTrace{Name: t.Name, Type: "scatter", Mode: "lines+markers", Visible: true,
				HoverTemplate: "%{hovertext}<extra>%{fullData.name}</extra>"}
			if !t.Visible {
				pt.Visible = "legendonly"
			}
			for _, v := range versions {
				y, ok := t.Points[v]
				m := byVersion[v].Meta
				pt.X = append(pt.X, v)
				pt.CustomData = append(pt.CustomData, m.RunURL)
				if !ok || math.IsNaN(y) || math.IsInf(y, 0) {
					pt.Y = append(pt.Y, nil)
					pt.HoverText = append(pt.HoverText, "")
					continue
				}
				pt.Y = append(pt.Y, &y)
				value := formatValue(y)
				if s.Unit != "" && s.Unit != "count" {
					value += " " + s.Unit
				}
				pt.HoverText = append(pt.HoverText, value+" · "+strings.Join(m.Inventories, ", "))
			}
			fig.Data = append(fig.Data, pt)
		}
		out = append(out, fig)
	}
	return out
}

// shortNote cuts each note line to 120 characters for the table.
func shortNote(note string) string {
	lines := strings.Split(note, "\n")
	for i, l := range lines {
		if r := []rune(l); len(r) > 120 {
			lines[i] = string(r[:120]) + "…"
		}
	}
	return strings.Join(lines, "\n")
}

// formatValue rounds for reading: 10,024 / 773 / 12.2 / 4 / 1.34 / 0.0782.
func formatValue(v float64) string {
	a := math.Abs(v)
	switch {
	case a >= 1000:
		s := strconv.FormatFloat(math.Round(a), 'f', 0, 64)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		if v < 0 {
			s = "-" + s
		}
		return s
	case a >= 100:
		return strconv.FormatFloat(v, 'f', 0, 64)
	case a >= 10:
		return trimZeros(strconv.FormatFloat(v, 'f', 1, 64))
	case a >= 1:
		return trimZeros(strconv.FormatFloat(v, 'f', 2, 64))
	default:
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
}

func trimZeros(s string) string {
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
