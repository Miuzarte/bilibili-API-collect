package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	switch sub {
	case "generate":
		cmdGenerate(args)
	case "test":
		cmdTest(args)
	case "validate":
		cmdValidate(args)
	case "sync-overrides":
		cmdSyncOverrides(args)
	default:
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("Usage:")
	fmt.Println("  openapi generate --docs <docsDir> --out <outDir> [--overrides <file>]")
	fmt.Println("  openapi test --docs <docsDir> --cookie-file <file> --out <report.json> [--module <name>] [--delay 180ms] [--only-failed <prev.json>]")
	fmt.Println("  openapi validate --dir <outDir>")
	fmt.Println("  openapi sync-overrides --report <report.json> --out <overrides.json>")
}

func cmdGenerate(args []string) {
	fs := flag.NewFlagSet("generate", flag.ExitOnError)
	docsDir := fs.String("docs", "../../docs", "path to docs directory")
	outDir := fs.String("out", "../../openapi", "path to output openapi directory")
	overridesPath := fs.String("overrides", "", "optional path to overrides.json")
	_ = fs.Parse(args)

	endpoints, err := ParseAllDocs(*docsDir)
	if err != nil {
		fatal(err)
	}

	var ov *OverrideConfig
	if *overridesPath != "" {
		if b, err := os.ReadFile(*overridesPath); err == nil {
			ov = &OverrideConfig{}
			if err := json.Unmarshal(b, ov); err != nil {
				fatal(fmt.Errorf("parse overrides: %w", err))
			}
		}
	}

	stats, err := GenerateAllOpenAPI(endpoints, ov, *outDir)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Generated OpenAPI 3.0.3 specs in %s: %d parsed endpoints, %d unique paths, %d module files\n",
		*outDir, stats.TotalEndpoints, stats.TotalPaths, stats.ModuleCount)
}

func cmdTest(args []string) {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	docsDir := fs.String("docs", "../../docs", "path to docs directory")
	cookieFile := fs.String("cookie-file", "", "path to file containing Bilibili cookie")
	outPath := fs.String("out", "test_results.json", "path to output JSON report")
	module := fs.String("module", "", "optional single module to test")
	delay := fs.Duration("delay", 180*time.Millisecond, "delay between requests")
	onlyFailed := fs.String("only-failed", "", "re-test only failing non-passed operations from previous report")
	_ = fs.Parse(args)

	cookie := os.Getenv("BILI_COOKIE")
	if *cookieFile != "" {
		b, err := os.ReadFile(*cookieFile)
		if err != nil {
			fatal(fmt.Errorf("read cookie-file: %w", err))
		}
		cookie = strings.TrimSpace(string(b))
	}
	if cookie == "" {
		fatal(fmt.Errorf("cookie required via --cookie-file or BILI_COOKIE"))
	}

	endpoints, err := ParseAllDocs(*docsDir)
	if err != nil {
		fatal(err)
	}

	onlyOps := map[string]bool{}
	if *onlyFailed != "" {
		b, err := os.ReadFile(*onlyFailed)
		if err != nil {
			fatal(fmt.Errorf("read only-failed report: %w", err))
		}
		var prev TestReport
		if err := json.Unmarshal(b, &prev); err != nil {
			fatal(err)
		}
		for _, r := range prev.Results {
			if r.Category != "passed" && r.Category != "fixed_by_wbi" && r.Category != "dry_probe_alive" {
				onlyOps[r.OperationID] = true
			}
		}
		fmt.Printf("Re-testing %d previously non-passing endpoints...\n", len(onlyOps))
	}

	cfg := RunnerConfig{
		Cookie:       cookie,
		DedeUserID:   ParseCookieField(cookie, "DedeUserID"),
		Delay:        *delay,
		ModuleFilter: *module,
		OnlyOps:      onlyOps,
	}

	report, err := RunLiveTests(endpoints, cfg)
	if err != nil {
		fatal(err)
	}

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fatal(err)
	}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(*outPath, b, 0o600); err != nil {
		fatal(err)
	}

	s := report.Summary
	fmt.Printf("\n=== Live Test Summary ===\n")
	fmt.Printf("Total: %d (SAFE_READ=%d, MUTATING_OR_AUTH=%d)\n", s.TotalEndpoints, s.SafeReadTotal, s.MutatingTotal)
	fmt.Printf("  passed:            %d\n", s.Passed)
	fmt.Printf("  fixed_by_wbi:      %d\n", s.FixedByWbi)
	fmt.Printf("  dry_probe_alive:   %d\n", s.DryProbeAlive)
	fmt.Printf("  app_auth_required: %d\n", s.AppAuthReq)
	fmt.Printf("  role_gated:        %d\n", s.RoleGated)
	fmt.Printf("  template_only:     %d\n", s.TemplateOnly)
	fmt.Printf("  login_or_risk:     %d\n", s.LoginOrRisk)
	fmt.Printf("  stale_or_param:    %d\n", s.StaleOrParam)
	fmt.Printf("  dead_or_404:       %d\n", s.DeadOr404)
	fmt.Printf("  network_error:     %d\n", s.NetworkError)
	fmt.Printf("Report written to: %s\n", *outPath)
}

func cmdValidate(args []string) {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	dir := fs.String("dir", "../../openapi", "path to openapi directory")
	_ = fs.Parse(args)

	if err := ValidateOpenAPIDir(*dir); err != nil {
		fatal(err)
	}
	fmt.Printf("Validation passed for %s\n", *dir)
}

func cmdSyncOverrides(args []string) {
	fs := flag.NewFlagSet("sync-overrides", flag.ExitOnError)
	reportPath := fs.String("report", "", "path to test_results.json")
	outPath := fs.String("out", "overrides.json", "path to overrides.json")
	_ = fs.Parse(args)

	if *reportPath == "" {
		fatal(fmt.Errorf("--report is required"))
	}
	b, err := os.ReadFile(*reportPath)
	if err != nil {
		fatal(err)
	}
	var report TestReport
	if err := json.Unmarshal(b, &report); err != nil {
		fatal(err)
	}

	ov := &OverrideConfig{Endpoints: make(map[string]EndpointOverride)}
	if existing, err := os.ReadFile(*outPath); err == nil {
		_ = json.Unmarshal(existing, ov)
		if ov.Endpoints == nil {
			ov.Endpoints = make(map[string]EndpointOverride)
		}
	}

	keys := make([]string, 0, len(report.Results))
	byID := make(map[string]TestResult, len(report.Results))
	for _, r := range report.Results {
		keys = append(keys, r.OperationID)
		byID[r.OperationID] = r
	}
	sort.Strings(keys)

	for _, id := range keys {
		r := byID[id]
		eo := ov.Endpoints[id]
		switch r.Category {
		case "passed":
			eo.Status = "verified"
		case "fixed_by_wbi":
			eo.Status = "verified"
			t := true
			eo.RequireWbi = &t
		case "dry_probe_alive":
			eo.Status = "dry-probed-alive"
		case "app_auth_required":
			eo.Status = "app-auth-required"
		case "role_gated":
			eo.Status = "role-gated"
		case "template_only":
			eo.Status = "template-only"
		case "dead_or_404":
			eo.Status = "deprecated"
			t := true
			eo.Deprecated = &t
		default:
			if r.Deprecated {
				eo.Status = "deprecated"
			} else if eo.Status == "" {
				eo.Status = r.Category
			}
		}
		ov.Endpoints[id] = eo
	}

	outBytes, err := json.MarshalIndent(ov, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(*outPath, append(outBytes, '\n'), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("Synced %d overrides to %s\n", len(ov.Endpoints), *outPath)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
	os.Exit(1)
}
