package plot

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"
	"k8s.io/apimachinery/pkg/api/resource"
)

// A measurement may be repeated on several nodes. Keep a mean instead of
// silently adding rates/percentiles or splitting comparison lines by machine.
type measurement struct {
	series Series
	sums   map[string]map[string]float64
	counts map[string]map[string]int
}
type collector map[string]*measurement

func (c collector) add(metric, unit, trace, version string, value float64) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	key := metric + "\x00" + unit
	m := c[key]
	if m == nil {
		m = &measurement{series: Series{Metric: metric, Title: metric, Unit: unit}, sums: map[string]map[string]float64{}, counts: map[string]map[string]int{}}
		c[key] = m
	}
	if m.sums[trace] == nil {
		m.sums[trace] = map[string]float64{}
		m.counts[trace] = map[string]int{}
	}
	m.sums[trace][version] += value
	m.counts[trace][version]++
}

func (c collector) series() []Series {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Series, 0, len(keys))
	for _, k := range keys {
		m := c[k]
		s := m.series
		names := make([]string, 0, len(m.sums))
		for n := range m.sums {
			names = append(names, n)
		}
		sort.Strings(names)
		// Total is the default visible line; namespace details stay opt-in.
		if _, ok := m.sums["total"]; ok {
			names = append([]string{"total"}, removeTotal(names)...)
		}
		repeated := false
		for _, n := range names {
			t := Trace{Name: n, Visible: n == "total" || m.sums["total"] == nil, Points: map[string]float64{}}
			for v, sum := range m.sums[n] {
				t.Points[v] = sum / float64(m.counts[n][v])
				repeated = repeated || m.counts[n][v] > 1
			}
			s.Traces = append(s.Traces, t)
		}
		if repeated {
			s.Title += " (mean across nodes/results)"
		}
		out = append(out, s)
	}
	return out
}

func removeTotal(names []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n != "total" {
			out = append(out, n)
		}
	}
	return out
}

// SuiteSeries collects benchmark measurements, not command configuration,
// timestamps or object IDs. The hvperf structs remain the result contract.
func SuiteSeries(runs []results.Run, suite string) []Series {
	if suite == FootprintSuite {
		return FootprintSeries(runs)
	}
	c := collector{}
	for _, r := range runs {
		if r.Suite != suite {
			continue
		}
		for _, sr := range r.Result {
			for _, cr := range sr.Results {
				if cr == nil || cr.State != suites.CaseResultStatePassed {
					continue
				}
				for _, cap := range cr.CapacityResults {
					if cap != nil {
						c.add(cr.CaseName+" / capacity", "count", cap.Resource, r.Version, float64(cap.Max))
					}
				}
				totals := map[string]float64{}
				for _, kr := range cr.K8sResourceResults {
					if kr == nil || kr.Err != "" {
						continue
					}
					for key, text := range kr.Data {
						q, err := resource.ParseQuantity(text)
						if err == nil {
							totals[key] += q.AsApproximateFloat64()
						}
					}
				}
				for key, value := range totals {
					unit := "count"
					if strings.Contains(key, "memory") || strings.Contains(key, "storage") {
						unit = "bytes"
					} else if strings.HasPrefix(key, "cpu.") {
						unit = "cores"
					}
					c.add(cr.CaseName+" / "+key, unit, "total", r.Version, value)
				}
				for _, mr := range cr.MetricResults {
					if mr != nil && mr.Err == "" {
						c.prometheus(cr.CaseName, r.Version, mr)
					}
				}
				for _, cmd := range cr.CmdResults {
					if cmd != nil && cmd.Err == "" {
						c.command(suite, cr.CaseName, r.Version, cmd)
					}
				}
			}
		}
	}
	return c.series()
}

var (
	// hvperf inserts elapsed seconds into these selectors. Fixed windows such as
	// [2m] and subquery resolution stay distinct; only the measurement window varies.
	measuredWindow = regexp.MustCompile(`\[[0-9]+s(:[0-9]+s)?\]`)
	pvcSelector    = regexp.MustCompile(`\bpvc\s*=\s*('[^']*'|"[^"]*")`)
	namespaceSet   = regexp.MustCompile(`namespace=~"[^"]*"`)
)

func normalizedQuery(q string) string {
	q = measuredWindow.ReplaceAllString(q, "[window$1]")
	q = pvcSelector.ReplaceAllString(q, `pvc="<run-pvc>"`)
	return namespaceSet.ReplaceAllString(q, `namespace=~"<system-namespaces>"`)
}

func (c collector) prometheus(caseName, version string, mr *suites.MetricResult) {
	metric := caseName + " / " + normalizedQuery(mr.Query)
	unit, scale := "value", 1.0
	switch {
	case strings.Contains(mr.Query, "memory") && strings.Contains(mr.Query, "bytes"):
		unit, scale = "GiB", gib
	case strings.Contains(mr.Query, "millicpu"):
		unit, scale = "cores", .001
	case strings.Contains(mr.Query, "cpu_usage_seconds_total"):
		unit = "cores"
	case strings.Contains(mr.Query, "seconds"):
		unit = "seconds"
	}
	// Sums of resource usage are additive; sums inside histogram_quantile are
	// bucket aggregation, NOT permission to add the resulting percentiles.
	additive := strings.Contains(mr.Query, "sum") && !strings.Contains(mr.Query, "histogram_quantile")
	type aggregate struct {
		sum float64
		n   int
	}
	groups := map[string]aggregate{}
	total := aggregate{}
	for _, sample := range mr.Samples {
		if sample == nil {
			continue
		}
		v := float64(sample.Value) * scale
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		total.sum += v
		total.n++
		// Namespace labels on exporter samples are not necessarily grouping labels.
		if strings.Contains(mr.Query, "by (namespace") {
			ns := string(sample.Metric["namespace"])
			if ns != "" {
				g := groups[ns]
				g.sum += v
				g.n++
				groups[ns] = g
			}
		}
	}
	if total.n == 0 {
		return
	}
	if !additive {
		total.sum /= float64(total.n)

	}
	c.add(metric, unit, "total", version, total.sum)
	if !additive {
		c[metric+"\x00"+unit].series.Title = metric + " (mean across samples)"
	}
	for ns, g := range groups {
		if !additive {
			g.sum /= float64(g.n)
		}
		c.add(metric, unit, ns, version, g.sum)
	}
}
