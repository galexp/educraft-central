package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/config"
	"github.com/techknights/educraft360-central/provisioner/internal/inspect"
	"github.com/techknights/educraft360-central/provisioner/internal/provision"
)

func main() {
	planFile := flag.String("plan-file", "", "validate and print a local job JSON without contacting Central")
	flag.Parse()
	logger := log.New(os.Stdout, "provisioner ", log.LstdFlags|log.LUTC)
	if len(flag.Args()) > 0 && (flag.Arg(0) == "inspect" || flag.Arg(0) == "doctor") {
		report := inspect.Run(context.Background(), flag.Arg(0), inspect.DefaultOptions())
		_ = inspect.Print(report)
		if flag.Arg(0) == "doctor" && !report.Ready {
			os.Exit(1)
		}
		return
	}
	if *planFile != "" {
		runPlan(*planFile, logger)
		return
	}
	cfg, err := config.Load()
	if err != nil {
		logger.Printf("configuration invalid: %v", err)
		os.Exit(2)
	}
	if cfg.DryRun {
		logger.Printf("dry-run mode enabled; no Central jobs will be claimed and no infrastructure will be modified (root=%s)", cfg.DeploymentRoot)
		<-shutdownContext().Done()
		return
	}
	if !cfg.ApplyEnabled {
		logger.Printf("apply mode is disabled; set PROVISIONER_APPLY_ENABLED=true only after adapter review")
		os.Exit(2)
	}
	logger.Printf("apply mode is unavailable until host adapters are explicitly configured (docker, mysql, filesystem, nginx and certificate adapters)")
	os.Exit(2)
}

func shutdownContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-signals; cancel() }()
	return ctx
}
func runPlan(filename string, logger *log.Logger) {
	data, err := os.ReadFile(filename)
	if err != nil {
		logger.Printf("plan file unreadable: %v", err)
		os.Exit(2)
	}
	var job central.Job
	if err = json.Unmarshal(data, &job); err != nil {
		logger.Printf("plan JSON invalid: %v", err)
		os.Exit(2)
	}
	root := os.Getenv("PROVISIONER_DEPLOYMENT_ROOT")
	if root == "" {
		root = "./provisioner-work"
	}
	plan, err := provision.BuildLocalPlan(job, root, nil)
	if err != nil {
		logger.Printf("plan invalid: %v", err)
		os.Exit(2)
	}
	encoded, _ := json.MarshalIndent(plan, "", "  ")
	fmt.Println(string(encoded))
}
