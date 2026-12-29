package intelligence

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestVersionCompatibilityRules(t *testing.T) {
	tests := []struct {
		required string
		current  string
		expected bool
	}{
		// Caret matches
		{"^18.0.0", "18.12.0", true},
		{"^18.0.0", "19.0.0", false},
		{"^18", "18.2.1", true},
		{"^3.9", "3.11.2", true},
		{"^3.9", "4.0.0", false},
		// Tilde matches
		{"~18.2.0", "18.2.5", true},
		{"~18.2.0", "18.3.0", false},
		// Gte matches
		{">=18.0.0", "20.10.0", true},
		{">=18.0.0", "16.14.0", false},
		// Wildcard
		{"20.x", "20.11.0", true},
		{"20.x", "21.0.0", false},
		// Exact / prefix
		{"20", "20.11.0", true},
		{"18", "20.11.0", false},
	}

	for _, tt := range tests {
		got := IsVersionCompatible(tt.required, tt.current)
		if got != tt.expected {
			t.Errorf("IsVersionCompatible(%q, %q) = %v; want %v", tt.required, tt.current, got, tt.expected)
		}
	}
}

func TestGoVersionCompatibility(t *testing.T) {
	if !IsGoVersionCompatible("1.22", "1.24.0") {
		t.Errorf("expected 1.24.0 to be compatible with go 1.22")
	}
	if IsGoVersionCompatible("1.25", "1.24.0") {
		t.Errorf("expected 1.24.0 to NOT be compatible with go 1.25")
	}
}

func TestDetectVirtualEnv(t *testing.T) {
	tempDir := t.TempDir()

	// No venv initially
	if got := DetectVirtualEnv(tempDir); got != "" {
		t.Errorf("expected empty venv, got %q", got)
	}

	// Create .venv with bin/python
	venvDir := filepath.Join(tempDir, ".venv", "bin")
	if err := os.MkdirAll(venvDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(venvDir, "python"), []byte("#!/bin/sh"), 0755); err != nil {
		t.Fatal(err)
	}

	got := DetectVirtualEnv(tempDir)
	if got != filepath.Join(tempDir, ".venv") {
		t.Errorf("expected %q, got %q", filepath.Join(tempDir, ".venv"), got)
	}
}

func TestRustRuntimeVersionRequirements(t *testing.T) {
	tests := []struct {
		name        string
		cargo       string
		pinFile     string
		installed   string
		requirement string
		compatible  bool
	}{
		{"older_than_msrv", "1.85.0", "", "1.84.9", ">=1.85.0", false},
		{"equal_to_msrv", "1.85.0", "", "1.85.0", ">=1.85.0", true},
		{"newer_than_msrv", "1.85.0", "", "1.89.0", ">=1.85.0", true},
		{"short_msrv", "1.85", "", "1.89.0", ">=1.85", true},
		{"compiler_prerelease", "1.85.0", "", "1.85.0-nightly", ">=1.85.0", true},
		{"rust_version_pin", "1.85.0", ".rust-version", "1.89.0", "1.85.0", false},
		{"rust_toolchain_pin", "1.85.0", "rust-toolchain", "1.89.0", "1.85.0", false},
		{"package_version_is_not_msrv", "", "", "1.89.0", "1.85.0", false},
		{"non_bare_constraint_is_unchanged", "^1.85.0", "", "2.0.0", "^1.85.0", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			manifest := "[package]\nname = \"msrv-test\"\nversion = \"1.85.0\"\n"
			if tt.cargo != "" {
				manifest += "rust-version = " + strconv.Quote(tt.cargo) + "\n"
			}
			if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if tt.pinFile != "" {
				if err := os.WriteFile(filepath.Join(root, tt.pinFile), []byte("1.85.0\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			model, err := Analyze(root)
			if err != nil {
				t.Fatal(err)
			}
			if model.Language != "Rust" {
				t.Fatalf("language = %q, want Rust", model.Language)
			}
			wantVersion := tt.cargo
			if wantVersion == "" || tt.pinFile != "" {
				wantVersion = "1.85.0"
			}
			if model.RuntimeVersion != wantVersion {
				t.Fatalf("runtime version = %q, want unchanged value %q", model.RuntimeVersion, wantVersion)
			}
			required := rustVersionRequirement(model)
			if required != tt.requirement {
				t.Fatalf("Rust requirement = %q, want %q", required, tt.requirement)
			}
			current := normalizeVersion("rustc " + tt.installed)
			if got := IsVersionCompatible(required, current); got != tt.compatible {
				t.Errorf("Rust %q with requirement %q: compatible = %v, want %v", current, required, got, tt.compatible)
			}
		})
	}
}

func TestCheckRuntimeCompatibilityCurrentHost(t *testing.T) {
	model := ProjectModel{
		Language:       "Go",
		RuntimeVersion: "1.20",
	}
	check := CheckRuntimeCompatibility(context.Background(), model)
	if !check.Compatible {
		t.Errorf("expected Go on current host to be compatible with 1.20: %v", check.Message)
	}
	if check.DetectedVersion == "" {
		t.Errorf("expected detected Go version to be non-empty")
	}
}
