package plot

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/harvester/hvperf/pkg/suites"
)

// Tool payloads are decoded from hvperf's CmdResult.Stdout; these are not
// replacement definitions for the hvperf result types.
func (c collector) command(suite, caseName, version string, cmd *suites.CmdResult) {
	prefix := caseName + " / "
	var obj map[string]any
	_ = json.Unmarshal([]byte(cmd.Stdout), &obj)
	switch suite {
	case "storage-kbench":
		jobs, _ := obj["jobs"].([]any)
		for _, raw := range jobs {
			job, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if n, _ := job["error"].(float64); n != 0 {
				continue
			}
			name, _ := job["jobname"].(string)
			for key, value := range job {
				switch key {
				case "job options", "job_start", "groupid", "error", "eta":
					continue
				}
				c.numeric(prefix+name, key, version, value, fioUnit)
			}
		}
		if disks, ok := obj["disk_util"].([]any); ok {
			for _, disk := range disks {
				c.numeric(prefix+"disk utilization", "", version, disk, fioUnit)
			}
		}
	case "network-benchmark":
		if strings.HasPrefix(caseName, "netperf ") {
			c.netperf(prefix+"netperf", version, cmd.Stdout)
		}
		if end, ok := obj["end"].(map[string]any); ok {
			c.numeric(caseName, "end", version, end, iperfUnit)
		}
	case "etcd-benchmark":
		if items, ok := obj["dataItems"].([]any); ok {
			for _, raw := range items {
				item, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				labels, _ := item["labels"].(map[string]any)
				op, _ := labels["Operation"].(string)
				if m := consistency.FindStringSubmatch(cmd.Cmd); len(m) > 1 {
					op += " (" + m[1] + ")"
				}
				unit, _ := item["unit"].(string)
				c.numeric(prefix+op, "", version, item["data"], func(string) string { return unit })
			}
		}
		if strings.Contains(cmd.Cmd, "endpoint ") {
			c.etcdEndpoint(prefix, version, cmd.Stdout)
		}
		if strings.Contains(cmd.Cmd, "check perf") {
			for _, m := range checkPerf.FindAllStringSubmatch(cmd.Stdout, -1) {
				value, err := strconv.ParseFloat(m[2], 64)
				if err != nil {
					continue
				}
				field, unit := m[1], "seconds"
				if field == "Throughput is" {
					field, unit = "Throughput", "writes/s"
				} else {
					field = strings.TrimSuffix(strings.TrimSuffix(field, " took"), " is")
				}
				c.add(prefix+"check perf", unit, field, version, value)
			}
		}
	}
}

// numeric groups the numeric leaves of final tool summaries by parent and unit.
// Arrays retain stream identity, but physical node names never become traces.
func (c collector) numeric(prefix, path, version string, value any, unit func(string) string) {
	switch v := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			switch key {
			case "socket", "start", "end":
				continue
			} // run-local handles/time offsets
			next := key
			if path != "" {
				next = path + "." + key
			}
			if number, ok := v[key].(float64); ok {
				metric := prefix
				if path != "" {
					metric += " / " + path
				}
				c.add(metric, unit(next), key, version, number)
			} else {
				c.numeric(prefix, next, version, v[key], unit)
			}
		}
	case []any:
		for i, item := range v {
			c.numeric(prefix, fmt.Sprintf("%s.%d", path, i), version, item, unit)
		}
	case float64:
		parent, field := "", path
		if i := strings.LastIndex(path, "."); i >= 0 {
			parent, field = path[:i], path[i+1:]
		}
		key := prefix
		if parent != "" {
			key += " / " + parent
		}
		c.add(key, unit(path), field, version, v)
	}
}

func fioUnit(path string) string {
	field := path[strings.LastIndex(path, ".")+1:]
	switch {
	case field == "N":
		return "count"
	case strings.Contains(path, "latency_ns.") || strings.Contains(path, "latency_us.") || strings.Contains(path, "latency_ms.") || strings.HasPrefix(path, "iodepth_") || field == "usr_cpu" || field == "sys_cpu" || field == "util" || field == "bw_agg":
		return "%"
	case strings.Contains(path, "_ns."):
		return "ns"
	case strings.Contains(path, "_us."):
		return "µs"
	case strings.Contains(path, "_ms."):
		return "ms"
	case field == "bw_bytes":
		return "bytes/s"
	case strings.HasPrefix(field, "bw_") && field != "bw_samples" || field == "bw":
		return "KiB/s"
	case strings.HasPrefix(field, "iops") && field != "iops_samples":
		return "IOPS"
	case field == "io_bytes":
		return "bytes"
	case field == "io_kbytes":
		return "KiB"
	case field == "runtime" || field == "job_runtime" || strings.HasSuffix(field, "ticks") || field == "in_queue":
		return "ms"
	case field == "elapsed":
		return "seconds"
	default:
		return "count"
	}
}

func iperfUnit(path string) string {
	field := path[strings.LastIndex(path, ".")+1:]
	switch {
	case field == "bits_per_second":
		return "bits/s"
	case field == "bytes":
		return "bytes"
	case field == "seconds":
		return "seconds"
	case strings.HasSuffix(field, "_ms"):
		return "ms"
	case strings.Contains(field, "rtt"):
		return "µs"
	case strings.Contains(path, "cpu_utilization_percent") || field == "lost_percent":
		return "%"
	case strings.Contains(field, "cwnd") || strings.Contains(field, "wnd"):
		return "bytes"
	default:
		return "count"
	}
}

func (c collector) netperf(metric, version, text string) {
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for key, text := range fields {
		value, err := strconv.ParseFloat(text, 64)
		if err != nil || value < 0 {
			continue
		} // -1 = unsupported counter
		unit := "count"
		if key == "THROUGHPUT" {
			unit = fields["THROUGHPUT_UNITS"]
		}
		if strings.HasSuffix(key, "_LATENCY") {
			unit = "µs"
		}
		c.add(metric, unit, key, version, value)
	}
}

var (
	consistency = regexp.MustCompile(`--consistency\s+([ls])\b`)
	checkPerf   = regexp.MustCompile(`(Throughput is|Slowest request took|Stddev is)\s+([0-9.eE+\-]+)`)
)

func (c collector) etcdEndpoint(prefix, version, text string) {
	var endpoints []map[string]any
	if json.Unmarshal([]byte(text), &endpoints) != nil {
		return
	}
	for _, e := range endpoints {
		if status, ok := e["Status"].(map[string]any); ok {
			for _, key := range []string{"dbSize", "dbSizeInUse", "dbSizeQuota"} {
				if v, ok := status[key].(float64); ok {
					c.add(prefix+"database size", "bytes", key, version, v)
				}
			}
		}
		if took, ok := e["took"].(string); ok {
			if d, err := time.ParseDuration(took); err == nil {
				c.add(prefix+"endpoint health", "seconds", "latency", version, d.Seconds())
			}
		}
	}
}
