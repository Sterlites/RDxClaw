package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Sterlites/RDxClaw/pkg/config"
	"github.com/Sterlites/RDxClaw/pkg/providers"
)

func doctorCmd() {
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
	}
	exitCode := runDoctorCLI(os.Args[2:], cfg, os.Stdout, os.Stderr)
	os.Exit(exitCode)
}

func runDoctorCLI(args []string, cfg *config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	live := fs.Bool("live", false, "Run live chat completion probes against all configured endpoints")
	strict := fs.Bool("strict", false, "Require ALL configured endpoints to succeed (default requires >=1)")
	timeout := fs.Duration("timeout", 15*time.Second, "Per-endpoint probe timeout")
	retries := fs.Int("retries", 0, "Extra retry attempts per endpoint on transient/timeout errors")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	endpoints, err := providers.ResolveEndpoints(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "Failed to resolve LLM endpoints: %v\n", err)
		return 1
	}
	if len(endpoints) == 0 {
		fmt.Fprintln(stderr, "No LLM endpoints configured. Set RDXCLAW_PROVIDER / RDXCLAW_API_KEY / RDXCLAW_FALLBACKS or configure ~/.rdxclaw/config.json.")
		return 1
	}

	if !*live {
		fmt.Fprintf(stdout, "RDxClaw Configuration Check (%d endpoint(s) resolved)\n", len(endpoints))
		fmt.Fprintln(stdout, strings.Repeat("=", 76))
		for _, ep := range endpoints {
			keyStr := ep.KeyMasked
			if keyStr == "" {
				keyStr = "(none)"
			}
			fmt.Fprintf(stdout, "  %-22s provider=%-10s model=%s\n", ep.ID, ep.ProviderName, ep.Model)
			fmt.Fprintf(stdout, "  %-22s url=%s  key=%s\n", "", providers.EndpointDisplayURL(ep), keyStr)
		}
		fmt.Fprintln(stdout, strings.Repeat("=", 76))
		fmt.Fprintln(stdout, "Tip: run `rdxclaw doctor --live` to execute live provider preflight probes.")
		return 0
	}

	report := providers.RunDoctor(context.Background(), endpoints, providers.DoctorOptions{
		Timeout:   *timeout,
		Retries:   *retries,
		Strict:    *strict,
		Prompt:    "Reply with OK",
		MaxTokens: 5,
	})
	providers.FormatDoctorReport(stdout, report)

	if report.Healthy() {
		return 0
	}
	return 1
}
