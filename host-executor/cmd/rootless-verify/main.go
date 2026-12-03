// Command rootless-verify performs read-only Level 2 evidence collection on a
// disposable Ubuntu VM. It never starts Docker and never falls back to a
// default context or socket.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/techknights/educraft360-central/host-executor/internal/dockerhelper"
)

func main() {
	configPath := flag.String("config", "", "strict JSON Level 2 evidence configuration")
	reportPath := flag.String("report", "", "optional report output path")
	flag.Parse()
	if *configPath == "" {
		fatal("-config is required")
	}
	b, err := os.ReadFile(*configPath)
	if err != nil {
		fatal(err.Error())
	}
	c, err := dockerhelper.DecodeRootlessEvidenceConfig(b)
	if err != nil {
		writeReport(*reportPath, dockerhelper.RootlessEvidenceReport{SchemaVersion: 1, Level: "2", GeneratedAt: time.Now().UTC(), Checks: []dockerhelper.EvidenceCheck{{Name: "configuration", Status: "failed", Detail: err.Error()}, {Name: "disposable_marker", Status: "unverified"}, {Name: "verifier_identity", Status: "unverified"}, {Name: "ambient_docker_configuration", Status: "unverified"}, {Name: "process_and_namespaces", Status: "unverified"}, {Name: "docker_daemon_identity", Status: "unverified"}, {Name: "rootless_environment_contract", Status: "unverified"}, {Name: "protected_resource_network_probe", Status: "unverified"}}})
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := dockerhelper.RunRootlessEvidence(ctx, c)
	writeReport(*reportPath, report)
	if !report.Ready {
		os.Exit(1)
	}
}

func writeReport(path string, report dockerhelper.RootlessEvidenceReport) {
	out, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fatal(err.Error())
	}
	out = append(out, '\n')
	if path != "" {
		if err := os.WriteFile(path, out, 0600); err != nil {
			fatal(err.Error())
		}
	} else {
		_, _ = os.Stdout.Write(out)
	}
}

func fatal(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(2) }
