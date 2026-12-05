package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanCommandFlags(t *testing.T) {
	tempDir := t.TempDir()
	packageJSON := `{
		"name": "plan-test",
		"version": "1.0.0",
		"scripts": {
			"dev": "node server.js"
		}
	}`
	if err := os.WriteFile(filepath.Join(tempDir, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatalf("failed to write package.json: %v", err)
	}

	t.Run("plan with --json", func(t *testing.T) {
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"plan", tempDir, "--json"})

		err := rootCmd.Execute()
		if err != nil {
			t.Fatalf("unexpected error executing plan command: %v", err)
		}

		out := buf.String()
		if !strings.Contains(out, `"project_name": "plan-test"`) {
			t.Fatalf("expected JSON output to contain 'plan-test', got: %s", out)
		}
	})

	t.Run("plan with --all", func(t *testing.T) {
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"plan", tempDir, "--all", "--json"})

		err := rootCmd.Execute()
		if err != nil {
			t.Fatalf("unexpected error executing plan with --all: %v", err)
		}

		out := buf.String()
		if !strings.Contains(out, `"project_name": "plan-test"`) {
			t.Fatalf("expected JSON output with --all to contain 'plan-test', got: %s", out)
		}
	})

	t.Run("plan rejects combining --only and --all", func(t *testing.T) {
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"plan", tempDir, "--all", "--only", "component:demo"})

		err := rootCmd.Execute()
		if err == nil {
			t.Fatal("expected error when combining --only and --all, got nil")
		}
		if !strings.Contains(err.Error(), "cannot combine --only and --all") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})
}

