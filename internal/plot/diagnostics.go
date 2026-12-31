package plot

import "github.com/harvester/hvperf/pkg/suites"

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
