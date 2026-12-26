package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Octo-sh/Octo-CLI/v2/internal/intelligence"
)

func TestRunExecutesWithIntelligenceEngine(t *testing.T) {
	// The legacy engine flag is completely removed; runCmd executes intelligence engine directly.
	if flag := runCmd.Flags().Lookup("engine"); flag != nil {
		t.Fatalf("expected engine flag to be removed from runCmd, but found: %v", flag)
	}

	// Verify that the optional --log-dir flag is registered on runCmd
	logDirFlag := runCmd.Flags().Lookup("log-dir")
	if logDirFlag == nil {
		t.Fatal("expected --log-dir flag to be registered on runCmd")
	}
}

func TestRunVerifyCycleLeavesZeroLogFilesInRepo(t *testing.T) {
	root := t.TempDir()

	packageJSON := `{"name":"no-log-demo","scripts":{"start":"echo web-service-running"}}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := intelligence.Analyze(root)
	if err != nil {
		t.Fatalf("failed to analyze project: %v", err)
	}

	planner := intelligence.DeterministicPlanner{
		DecisionProvider: intelligence.DeterministicDecisionProvider{},
	}
	plan, err := planner.Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("planning failed: %v", err)
	}

	env, err := intelligence.ResolveProjectEnvironment(root, model)
	if err != nil {
		t.Fatalf("env resolution failed: %v", err)
	}

	resolver := intelligence.NewRuntimeResolver()

	// 1. Execute run cycle with default options (logs go to OS temp directory, NOT repo)
	report := intelligence.ExecutePlanReportWithOptions(context.Background(), model, plan, resolver, env, intelligence.ExecutionOptions{
		Silent: true,
	})
	if !report.Success {
		t.Fatalf("execution failed: %s", report.FailureReason)
	}

	// 2. Execute verify cycle
	verifyCmd.SetContext(context.Background())
	verifyCmd.SetArgs([]string{root})
	_ = verifyCmd.Flags().Set("json", "true")
	if err := verifyCmd.RunE(verifyCmd, []string{root}); err != nil {
		t.Fatalf("verify failed: %v", err)
	}

	// 3. Assert zero .log files or .octo/logs directory exist in the target repository
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".log") {
			t.Errorf("found untracked .log file in repo directory: %s", path)
		}
		if d.IsDir() && d.Name() == "logs" && strings.Contains(path, ".octo") {
			t.Errorf("found .octo/logs directory in repo directory: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("failed to walk repository tree: %v", err)
	}

	// 4. Verify that logs were placed in DefaultLogDir under OS temp
	if report.LogDir == "" {
		t.Fatal("expected report.LogDir to be populated")
	}
	if !strings.HasPrefix(report.LogDir, filepath.Clean(os.TempDir())) {
		t.Fatalf("expected LogDir to reside under OS temp dir %s, got %s", os.TempDir(), report.LogDir)
	}
	logFileInTemp := filepath.Join(report.LogDir, "no-log-demo.log")
	if _, err := os.Stat(logFileInTemp); err != nil {
		t.Fatalf("expected log file to exist in temp dir %s: %v", logFileInTemp, err)
	}

	// 5. Test explicit --log-dir custom path
	customLogDir := t.TempDir()
	customReport := intelligence.ExecutePlanReportWithOptions(context.Background(), model, plan, resolver, env, intelligence.ExecutionOptions{
		Silent: true,
		LogDir: customLogDir,
	})
	if !customReport.Success {
		t.Fatalf("custom log dir execution failed: %s", customReport.FailureReason)
	}
	customLogFile := filepath.Join(customLogDir, "no-log-demo.log")
	if _, err := os.Stat(customLogFile); err != nil {
		t.Fatalf("expected custom log file to exist at %s: %v", customLogFile, err)
	}
}
