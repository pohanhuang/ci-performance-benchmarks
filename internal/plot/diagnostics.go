package plot

import (
	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"
)

// A successful process can still contain ERROR or SKIP cases. Do not call a
// partially executed suite PASS merely because its exit code is zero.
func runResult(r results.Run) string {
	if r.Result == nil {
		return "NO RESULT"
	}
	if r.Meta.ExitCode != 0 {
		return "ERROR"
	}
	passed, skipped, unknown := 0, 0, false
	for _, sr := range r.Result {
		if sr.Err != "" {
			return "ERROR"
		}
		for _, c := range sr.Results {
			if c == nil {
				continue
			}
			switch c.State {
			case suites.CaseResultStatePassed:
				passed++
			case suites.CaseResultStateSkipped:
				skipped++
			case suites.CaseResultStateErrored:
				return "ERROR"
			default:
				unknown = true
			}
		}
	}
	switch {
	case unknown || passed+skipped == 0:
		return "UNKNOWN"
	case passed > 0 && skipped > 0:
		return "PARTIAL"
	case skipped > 0:
		return "SKIP"
	default:
		return "PASS"
	}
}

// Errors can live on an individual measurement even when SuiteResult.Err is empty.
func caseNotes(c *suites.CaseResult) []string {
	var notes []string
	seen := map[string]bool{}
	add := func(err string) {
		if err != "" && !seen[err] {
			notes = append(notes, c.CaseName+": "+err)
			seen[err] = true
		}
	}
	add(c.Err)
	for _, r := range c.CapacityResults {
		if r != nil {
			add(r.Err)
			add(r.CleanupErr)
		}
	}
	for _, r := range c.CmdResults {
		if r != nil {
			add(r.Err)
		}
	}
	for _, r := range c.K8sResourceResults {
		if r != nil {
			add(r.Err)
		}
	}
	for _, r := range c.MetricResults {
		if r != nil {
			add(r.Err)
			for _, w := range r.Warnings {
				add("warning: " + w)
			}
		}
	}
	for _, r := range c.PodLogResults {
		if r != nil {
			add(r.Err)
		}
	}
	return notes
}
