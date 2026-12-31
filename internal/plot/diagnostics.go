package plot

import "github.com/harvester/hvperf/pkg/suites"

// caseNotes explains a case that did not simply pass. Errors can live on an
// individual measurement even when SuiteResult.Err is empty, and an ERROR or
// SKIP case with no message still gets a line, so it is never hidden.
func caseNotes(c *suites.CaseResult) []string {
	label := c.CaseName
	if c.State != suites.CaseResultStatePassed {
		label += " (" + string(c.State) + ")"
	}
	var notes []string
	seen := map[string]bool{}
	add := func(err string) {
		if err != "" && !seen[err] {
			notes = append(notes, label+": "+err)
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
	if len(notes) == 0 && c.State != suites.CaseResultStatePassed {
		notes = append(notes, label)
	}
	return notes
}
