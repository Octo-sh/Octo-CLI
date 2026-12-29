package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvCommandJSON(t *testing.T) {
	t.Setenv("OCTO_TEST_COLOR", "blue")
	t.Setenv("OCTO_TEST_SIZE", "")
	t.Setenv("OCTO_TEST_THEME", "")

	var status struct {
		Total           int      `json:"total_variables"`
		Present         []string `json:"present"`
		MissingRequired []string `json:"missing_required"`
		MissingOptional []string `json:"missing_optional"`
	}
	runJSONCommand(t, "env", `spec: octo.dev/v1
environment:
  required:
    OCTO_TEST_COLOR: {}
    OCTO_TEST_SIZE: {}
  optional:
    OCTO_TEST_THEME: {}
`, &status)

	if status.Total != 3 || !slices.Equal(status.Present, []string{"OCTO_TEST_COLOR"}) ||
		!slices.Equal(status.MissingRequired, []string{"OCTO_TEST_SIZE"}) ||
		!slices.Equal(status.MissingOptional, []string{"OCTO_TEST_THEME"}) {
		t.Fatalf("unexpected environment counts or categories: %+v", status)
	}
}

func TestEnvTemplateCommand(t *testing.T) {
	tempDir := t.TempDir()
	packageJSON := `{
		"name": "template-test",
		"version": "1.0.0"
	}`
	if err := os.WriteFile(filepath.Join(tempDir, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatalf("failed to write package.json: %v", err)
	}

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"env", "template", tempDir})

	err := rootCmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error executing env template command: %v", err)
	}
}
