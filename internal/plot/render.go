package plot

import (
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
	"github.com/harvester/ci-performance-benchmarks/internal/results"
)

//go:embed page.html.tmpl
var pageTmpl string

var page = template.Must(template.New("page").Parse(pageTmpl))

type pageData struct {
	Suite   string
	Suites  []string // config suites that have runs (sidebar)
	Cases   []string
	Status  []statusRow
	Figures []figure
}

type statusRow struct {
	Version, Inventories, Commit, RunAt, RunURL string
	Nodes                                       int
	Result, ResultURL, Note                     string
	States                                      []string // one per pageData.Cases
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
	caseIdx := map[string]int{}
	for _, v := range versions {
		for _, sr := range byVersion[v].Result {
			for _, c := range sr.Results {
				if c != nil {
					if _, ok := caseIdx[c.CaseName]; !ok {
						caseIdx[c.CaseName] = len(d.Cases)
						d.Cases = append(d.Cases, c.CaseName)
					}
				}
			}
		}
	}
	for _, v := range versions {
		r := byVersion[v]
		row := statusRow{
			Version: v, Inventories: strings.Join(r.Meta.Inventories, ", "), Nodes: r.Meta.NodeCount,
			Commit: short(r.Meta.HvperfCommit), RunAt: r.Meta.StartedAt.UTC().Format("2006-01-02 15:04Z"), RunURL: r.Meta.RunURL,
			Result: runResult(r), States: make([]string, len(d.Cases)),
		}
		if r.Result == nil {
			row.Note = fmt.Sprintf("no result (exit %d)", r.Meta.ExitCode)
		} else {
			row.ResultURL = fmt.Sprintf("../../results/release/%s/%s/result.json", v, suite)
			var errs []string
			if r.Meta.ExitCode != 0 {
				errs = append(errs, fmt.Sprintf("hvperf exited with code %d", r.Meta.ExitCode))
			}
			for _, sr := range r.Result {
				if sr.Err != "" {
					errs = append(errs, sr.Err)
				}
				for _, c := range sr.Results {
					if c != nil {
						row.States[caseIdx[c.CaseName]] = string(c.State)
						errs = append(errs, caseNotes(c)...)
					}
				}
			}
			row.Note = strings.Join(errs, "\n")
		}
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
		fig := figure{ID: fmt.Sprintf("chart-%d", len(out)), Metric: s.Metric,
			Title: s.Title + " (" + s.Unit + ")", Layout: map[string]any{
				"xaxis":  map[string]any{"title": map[string]any{"text": "Harvester version"}, "type": "category", "categoryorder": "array", "categoryarray": versions},
				"yaxis":  map[string]any{"title": map[string]any{"text": s.Unit}, "rangemode": "tozero"},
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
				pt.HoverText = append(pt.HoverText, fmt.Sprintf("%s<br>%.6g %s<br>%s, %d node(s)<br>hvperf %s<br>%s",
					v, y, s.Unit, strings.Join(m.Inventories, ", "), m.NodeCount, short(m.HvperfCommit), m.StartedAt.Format("2006-01-02 15:04Z")))
			}
			fig.Data = append(fig.Data, pt)
		}
		out = append(out, fig)
	}
	return out
}

func short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
