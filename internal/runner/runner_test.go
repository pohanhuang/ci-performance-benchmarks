package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/harvester/ci-performance-benchmarks/internal/results"
	"github.com/harvester/hvperf/pkg/suites"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

// stub hvperf: logs its args, then behaves by suite name ($2).
const stubHvperf = `#!/usr/bin/env bash
echo "$*" >>"$(dirname "$0")/hvperf.log"
case "$2" in
bad) exit 3 ;;
junk) echo "not json" ;;
*) echo "[{\"Name\":\"$2\"}]" ;;
esac
`

type env struct {
	opts Options
	dir  string
	log  *bytes.Buffer
}

func newEnv(t *testing.T, suiteList string, objects ...runtime.Object) *env {
	t.Helper()
	dir := t.TempDir()
	hv := filepath.Join(dir, "hvperf")
	if err := os.WriteFile(hv, []byte(stubHvperf), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("suites: ["+suiteList+"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cooldown := time.Millisecond
	log := &bytes.Buffer{}
	return &env{dir: dir, log: log, opts: Options{
		Config: cfg, Results: filepath.Join(dir, "results"), Hvperf: hv, Kubeconfig: "/kc",
		Version: "v1.9.0", ImageURL: "http://h/iso", HvperfCommit: "abc1234", Cluster: "hvperf-1",
		Inventory: "hp-43", NodeCount: 1, RunURL: "https://x/runs/1",
		Kube: k8sfake.NewClientset(objects...), NamespaceTimeout: 5 * time.Second,
		Cooldown: &cooldown, Log: log,
	}}
}

func (e *env) calls(t *testing.T) []string {
	b, err := os.ReadFile(filepath.Join(e.dir, "hvperf.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (e *env) meta(t *testing.T, suite string) results.Meta {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(results.Dir(e.opts.Results, "v1.9.0", suite), "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m results.Meta
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func (e *env) hasResult(suite string) bool {
	_, err := os.Stat(filepath.Join(results.Dir(e.opts.Results, "v1.9.0", suite), "result.json"))
	return err == nil
}

func terminating() *corev1.Namespace {
	now := metav1.Now()
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: suites.DefaultNamespace, DeletionTimestamp: &now, Finalizers: []string{"kubernetes"},
	}}
}

func TestRun(t *testing.T) {
	nsPollInterval = 10 * time.Millisecond
	ctx := context.Background()

	t.Run("order", func(t *testing.T) {
		e := newEnv(t, "a, ok")
		e.opts.Only = []string{"ok", "a"}
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		c := e.calls(t)
		if len(c) != 2 || !strings.HasPrefix(c[0], "run a -o json --kubeconfig /kc") || !strings.HasPrefix(c[1], "run ok ") {
			t.Fatalf("calls %q", c)
		}
		if !e.hasResult("a") || !e.hasResult("ok") {
			t.Fatal("missing result.json")
		}
		m := e.meta(t, "ok")
		if m.Inventories[0] != "hp-43" || m.HvperfCommit != "abc1234" || m.Suite != "ok" || m.StartedAt.IsZero() {
			t.Fatalf("meta %+v", m)
		}
	})

	t.Run("cooldown", func(t *testing.T) {
		e := newEnv(t, "a, b, c")
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(e.log.String(), "cooldown "); n != 2 {
			t.Fatalf("cooldown logged %d times:\n%s", n, e.log)
		}
	})

	t.Run("failing_suite", func(t *testing.T) {
		e := newEnv(t, "bad, ok")
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if m := e.meta(t, "bad"); m.ExitCode != 3 {
			t.Fatalf("bad exitCode %d", m.ExitCode)
		}
		if e.hasResult("bad") || !e.hasResult("ok") {
			t.Fatal("want no bad/result.json and an ok/result.json")
		}
	})

	t.Run("invalid_json", func(t *testing.T) {
		e := newEnv(t, "junk")
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if e.hasResult("junk") || e.meta(t, "junk").ExitCode != 0 {
			t.Fatal("want no result.json and exitCode 0")
		}
	})

	t.Run("hvperf_config", func(t *testing.T) {
		e := newEnv(t, "a")
		e.opts.HvperfConfig = "/etc/hv.yaml"
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if c := e.calls(t); !strings.HasSuffix(c[0], "--config /etc/hv.yaml") {
			t.Fatalf("calls %q", c)
		}
	})

	t.Run("namespace_wait", func(t *testing.T) {
		e := newEnv(t, "a", terminating())
		go func() {
			time.Sleep(50 * time.Millisecond)
			_ = e.opts.Kube.CoreV1().Namespaces().Delete(ctx, suites.DefaultNamespace, metav1.DeleteOptions{})
		}()
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if len(e.calls(t)) != 1 || !strings.Contains(e.log.String(), "waiting for namespace "+suites.DefaultNamespace) {
			t.Fatalf("calls %q log %s", e.calls(t), e.log)
		}
	})

	t.Run("active_namespace_no_wait", func(t *testing.T) {
		active := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: suites.DefaultNamespace}}
		e := newEnv(t, "a", active)
		e.opts.NamespaceTimeout = 100 * time.Millisecond
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if len(e.calls(t)) != 1 || e.meta(t, "a").ExitCode != 0 {
			t.Fatalf("calls %q log %s", e.calls(t), e.log)
		}
	})

	t.Run("namespace_timeout", func(t *testing.T) {
		e := newEnv(t, "a, b", terminating())
		e.opts.NamespaceTimeout = 100 * time.Millisecond
		if err := Run(ctx, e.opts); err != nil {
			t.Fatal(err)
		}
		if c := e.calls(t); len(c) != 0 {
			t.Fatalf("hvperf ran: %q", c)
		}
		for _, s := range []string{"a", "b"} {
			if m := e.meta(t, s); m.ExitCode != -1 {
				t.Fatalf("%s exitCode %d", s, m.ExitCode)
			}
		}
		if !strings.Contains(e.log.String(), "still being deleted") {
			t.Fatalf("log %s", e.log)
		}
	})
}

func TestValidate(t *testing.T) {
	err := (Options{Config: "c"}).Validate()
	if err == nil {
		t.Fatal("want error")
	}
	for _, f := range []string{"--results", "--hvperf", "--kubeconfig", "--version", "--image-url",
		"--hvperf-commit", "--cluster", "--inventory", "--node-count", "--run-url"} {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("error %q does not name %s", err, f)
		}
	}
	if strings.Contains(err.Error(), "--config") {
		t.Errorf("error %q names --config, which was set", err)
	}
}
