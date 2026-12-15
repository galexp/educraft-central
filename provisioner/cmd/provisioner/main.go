package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/techknights/educraft360-central/provisioner/internal/central"
	"github.com/techknights/educraft360-central/provisioner/internal/config"
	"github.com/techknights/educraft360-central/provisioner/internal/infra"
	"github.com/techknights/educraft360-central/provisioner/internal/inspect"
	"github.com/techknights/educraft360-central/provisioner/internal/jobs"
	"github.com/techknights/educraft360-central/provisioner/internal/provision"
)

func main() {
	planFile := flag.String("plan-file", "", "validate and print a local job JSON without contacting Central")
	flag.Parse()
	logger := log.New(os.Stdout, "provisioner ", log.LstdFlags|log.LUTC)
	if len(flag.Args()) > 0 && flag.Arg(0) == "preflight" {
		report := infra.RunProductionPreflight(context.Background(), productionPreflightConfig())
		data, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(data))
		if !report.Ready {
			os.Exit(1)
		}
		return
	}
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
	adapters, err := buildApplyAdapters(cfg)
	if err != nil {
		logger.Printf("apply mode configuration rejected: %v", err)
		os.Exit(2)
	}
	client := &central.Client{BaseURL: cfg.CentralURL, Identity: cfg.ProvisionerID, Secret: cfg.ProvisionerSecret}
	worker := jobs.Worker{Central: client, Root: cfg.DeploymentRoot, AllowedDomains: cfg.AllowedDomains,
		AllowedAppImages: splitEnv("PROVISIONER_ALLOWED_APP_IMAGES"), AllowedWebImages: splitEnv("PROVISIONER_ALLOWED_WEB_IMAGES"),
		ProjectPrefix: cfg.ProjectPrefix, RoutingNetwork: cfg.RoutingNetwork, PollInterval: cfg.PollInterval, Logger: logger,
		Orchestrator: &jobs.Orchestrator{Central: client, Adapters: adapters, Locks: jobs.NewDeploymentLocks()},
	}
	if len(worker.AllowedAppImages) == 0 || len(worker.AllowedWebImages) == 0 {
		logger.Print("approved immutable image allowlists required")
		os.Exit(2)
	}
	logger.Print("apply worker starting with explicit host adapters")
	if err := worker.Run(shutdownContext()); err != nil && err != context.Canceled {
		logger.Printf("worker stopped: %v", err)
		os.Exit(1)
	}
}

func productionPreflightConfig() infra.ProductionPreflightConfig {
	return infra.ProductionPreflightConfig{
		Coexistence: infra.CoexistenceConfig{
			RootlessSocket: os.Getenv("PROVISIONER_ROOTLESS_SOCKET"), DataRoot: os.Getenv("PROVISIONER_ROOTLESS_DATA_ROOT"), RuntimeDir: os.Getenv("PROVISIONER_ROOTLESS_RUNTIME_DIR"),
			ServiceUID: envUint32("PROVISIONER_ROOTLESS_UID"), ServiceGID: envUint32("PROVISIONER_ROOTLESS_GID"), ProductionSockets: splitEnv("PROVISIONER_PRODUCTION_SOCKETS"), ProductionRoots: splitEnv("PROVISIONER_PRODUCTION_ROOTS"), ReservedPorts: []int{envInt("PROVISIONER_SCHOOL_WEB_PORT")}, MinFreeBytes: uint64(envInt("PROVISIONER_MIN_FREE_BYTES")), MinCPUs: envInt("PROVISIONER_MIN_CPUS"),
		},
		CentralURL: os.Getenv("CENTRAL_API_URL"), ProvisionerID: os.Getenv("PROVISIONER_ID"), ProvisionerSecretConfigured: os.Getenv("PROVISIONER_SECRET") != "", SchoolID: os.Getenv("PREFLIGHT_SCHOOL_ID"), DeploymentSlug: os.Getenv("PREFLIGHT_DEPLOYMENT_SLUG"), Domain: os.Getenv("PREFLIGHT_DOMAIN"), AppImage: os.Getenv("PREFLIGHT_APP_IMAGE"), WebImage: os.Getenv("PREFLIGHT_WEB_IMAGE"), DatabaseDestination: os.Getenv("PROVISIONER_DATABASE_DESTINATION"), RedisDestination: os.Getenv("PROVISIONER_REDIS_DESTINATION"), GatewayConfigPath: os.Getenv("PROVISIONER_GATEWAY_CONFIG"), CertificateDirectory: os.Getenv("PROVISIONER_CERTIFICATE_DIRECTORY"), BackupRoot: os.Getenv("PROVISIONER_BACKUP_ROOT"), CredentialReferenceConfigured: os.Getenv("PROVISIONER_CREDENTIAL_REFERENCE") == "true",
	}
}
func splitEnv(key string) []string {
	var out []string
	for _, value := range strings.Split(os.Getenv(key), ",") {
		if strings.TrimSpace(value) != "" {
			out = append(out, strings.TrimSpace(value))
		}
	}
	return out
}
func envInt(key string) int { n, _ := strconv.Atoi(os.Getenv(key)); return n }
func envUint32(key string) uint32 {
	n, _ := strconv.ParseUint(os.Getenv(key), 10, 32)
	return uint32(n)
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
