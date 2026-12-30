// Command runner runs the hvperf suites from config.yaml (intersected with --only)
// against a cluster and writes results/release/<version>/<suite>/. It does no git
// operations.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/harvester/ci-performance-benchmarks/internal/config"
	"github.com/harvester/ci-performance-benchmarks/internal/runner"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "::error::runner: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	var o runner.Options
	var only string
	var dryRun bool
	fs := flag.NewFlagSet("runner", flag.ContinueOnError)
	fs.StringVar(&o.Config, "config", "", "config.yaml")
	fs.StringVar(&o.Results, "results", "", "results root (writes <results>/release/...)")
	fs.StringVar(&o.Hvperf, "hvperf", "", "hvperf binary")
	fs.StringVar(&o.Kubeconfig, "kubeconfig", "", "target cluster kubeconfig")
	fs.StringVar(&o.HvperfConfig, "hvperf-config", "", "hvperf --config file (optional)")
	fs.StringVar(&only, "only", "", "comma-separated suites to run; empty = all of config.yaml")
	fs.StringVar(&o.Version, "version", "", "Harvester version")
	fs.StringVar(&o.ImageURL, "image-url", "", "ISO base URL")
	fs.StringVar(&o.HvperfCommit, "hvperf-commit", "", "harvester-perf commit hvperf was built from")
	fs.StringVar(&o.Cluster, "cluster", "", "seeder Cluster name")
	fs.StringVar(&o.Inventory, "inventory", "", "seeder inventory")
	fs.IntVar(&o.NodeCount, "node-count", 0, "cluster node count")
	fs.StringVar(&o.RunURL, "run-url", "", "CI run URL")
	fs.DurationVar(&o.NamespaceTimeout, "namespace-timeout", runner.DefaultNamespaceTimeout, "max wait for a terminating hvperf namespace")
	fs.BoolVar(&dryRun, "dry-run", false, "only check config.yaml and --only, print the suites, and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	for _, s := range strings.Split(only, ",") {
		if s = strings.TrimSpace(s); s != "" {
			o.Only = append(o.Only, s)
		}
	}
	o.Log = os.Stderr
	if dryRun {
		cfg, err := config.Load(o.Config)
		if err != nil {
			return err
		}
		suites, warnings, err := config.Select(cfg, o.Only)
		for _, w := range warnings {
			fmt.Fprintf(o.Log, "::warning::%s\n", w)
		}
		if err != nil {
			return err
		}
		fmt.Printf("suites: %s (cooldown %s)\n", strings.Join(suites, ","), cfg.Cooldown)
		return nil
	}
	if err := o.Validate(); err != nil {
		return err
	}
	rc, err := clientcmd.BuildConfigFromFlags("", o.Kubeconfig)
	if err != nil {
		return err
	}
	if o.Kube, err = kubernetes.NewForConfig(rc); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runner.Run(ctx, o)
}
