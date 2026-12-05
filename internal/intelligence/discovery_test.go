package intelligence

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyzeDiscoversDeclaredWorkspaceComponents(t *testing.T) {
	root := t.TempDir()

	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	write("package.json", `{
		"name": "stack",
		"private": true,
		"workspaces": ["apps/*"],
		"scripts": {"dev": "echo root"}
	}`)
	write("apps/api/package.json", `{
		"name": "@demo/api",
		"scripts": {"dev": "node server.js"}
	}`)
	write("apps/web/package.json", `{
		"name": "@demo/web",
		"scripts": {"dev": "next dev"},
		"dependencies": {"@demo/api": "workspace:*"}
	}`)
	write("apps/web/pnpm-lock.yaml", "lockfileVersion: '9.0'")

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}

	if !model.Monorepo {
		t.Fatal("expected monorepo")
	}
	if len(model.Components) != 2 {
		t.Fatalf("components=%d, want 2", len(model.Components))
	}

	web := findComponent(model.Components, "@demo/web")
	if web == nil {
		t.Fatal("web component not found")
	}
	if len(web.DependsOn) != 1 || web.DependsOn[0] != "@demo/api" {
		t.Fatalf("web dependencies=%v", web.DependsOn)
	}
	if web.Path != "apps/web" {
		t.Fatalf("web path=%q", web.Path)
	}
	if len(web.Evidence) == 0 {
		t.Fatal("expected component evidence")
	}
}

func TestPnpmWorkspaceDiscoveryUsesDeclaredPackages(t *testing.T) {
	root := t.TempDir()

	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	write("package.json", `{
		"name": "stack",
		"scripts": {"dev": "echo root"}
	}`)
	write("pnpm-workspace.yaml", "packages:\n  - 'services/*'\n")
	write("services/api/package.json", `{
		"name": "api",
		"scripts": {"dev": "node server.js"}
	}`)
	write("services/worker/package.json", `{
		"name": "worker",
		"scripts": {"dev": "node worker.js"}
	}`)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Components) != 2 {
		t.Fatalf("components=%d, want 2", len(model.Components))
	}
	if model.Components[0].Path != "services/api" || model.Components[1].Path != "services/worker" {
		t.Fatalf("components=%+v", model.Components)
	}
}

func findComponent(components []Component, name string) *Component {
	for i := range components {
		if components[i].Name == name {
			return &components[i]
		}
	}
	return nil
}

func TestGoWorkspaceDiscovery(t *testing.T) {
	root := t.TempDir()

	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	write("go.work", `go 1.24
use (
	./services/api
	./services/web
)
`)
	write("services/api/go.mod", "module example.com/api\n\ngo 1.24\n")
	write("services/api/main.go", "package main\nfunc main() {}\n")

	write("services/web/go.mod", "module example.com/web\n\ngo 1.24\nrequire example.com/api v0.0.0\n")
	write("services/web/main.go", "package main\nfunc main() {}\n")
	write("services/web/web.go", "package main\n")

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}

	if !model.Monorepo {
		t.Fatal("expected Go workspace to be detected as monorepo")
	}
	if len(model.Components) != 2 {
		t.Fatalf("expected 2 components, got %d", len(model.Components))
	}

	web := findComponent(model.Components, "web")
	if web == nil {
		t.Fatal("web component not found")
	}
	if len(web.DependsOn) != 1 || web.DependsOn[0] != "api" {
		t.Fatalf("expected web to depend on api: %v", web.DependsOn)
	}
	if web.RunCommand != "go run ." {
		t.Fatalf("expected run command 'go run .', got %q", web.RunCommand)
	}
}

func TestCargoWorkspaceDiscovery(t *testing.T) {
	root := t.TempDir()

	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	write("Cargo.toml", `[workspace]
members = [
	"crates/cli",
	"crates/core",
]
`)
	write("crates/core/Cargo.toml", `[package]
name = "core"
version = "0.1.0"
`)
	write("crates/core/src/lib.rs", "pub fn hello() {}")

	write("crates/cli/Cargo.toml", `[package]
name = "cli"
version = "0.1.0"

[dependencies]
core = { path = "../core" }
`)
	write("crates/cli/src/main.rs", "fn main() {}")

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}

	if !model.Monorepo {
		t.Fatal("expected Cargo workspace to be detected as monorepo")
	}
	if len(model.Components) != 2 {
		t.Fatalf("expected 2 components, got %d", len(model.Components))
	}

	cli := findComponent(model.Components, "cli")
	if cli == nil {
		t.Fatal("cli component not found")
	}
	if len(cli.DependsOn) != 1 || cli.DependsOn[0] != "core" {
		t.Fatalf("expected cli to depend on core: %v", cli.DependsOn)
	}
	if cli.RunCommand != "cargo run -p cli" {
		t.Fatalf("expected run command 'cargo run -p cli', got %q", cli.RunCommand)
	}
}

func TestDiscoveryPythonSetupPy(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "setup.py"), []byte("from setuptools import setup\nsetup(name='myapp')\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "app.py"), []byte("print('hello')\n"), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Components) != 1 {
		t.Fatalf("expected 1 component, got %d", len(model.Components))
	}
	if model.Components[0].Language != "Python" {
		t.Fatalf("expected Python language, got %s", model.Components[0].Language)
	}
}

func TestDiscoveryPythonPipfile(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "Pipfile"), []byte("[packages]\nflask = \"*\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "autoapp.py"), []byte("print('app')\n"), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Components) != 1 {
		t.Fatalf("expected 1 component, got %d", len(model.Components))
	}
	if model.Components[0].Language != "Python" {
		t.Fatalf("expected Python language, got %s", model.Components[0].Language)
	}
	if model.Components[0].PackageManager != "pipenv" {
		t.Fatalf("expected pipenv package manager, got %s", model.Components[0].PackageManager)
	}
}

func TestDiscoveryPythonRequirementsSubfolder(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "requirements"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "requirements", "prod.txt"), []byte("flask==2.0.0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "run.py"), []byte("print('run')\n"), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Components) != 1 {
		t.Fatalf("expected 1 component, got %d", len(model.Components))
	}
	if model.Components[0].Language != "Python" {
		t.Fatalf("expected Python language, got %s", model.Components[0].Language)
	}
}

func TestDiscoveryNodeRedRootAppWithTestSubdir(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{
		"name": "node-red",
		"version": "1.0.0",
		"scripts": {
			"start": "node red.js"
		}
	}`), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "test", "resources"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "test", "resources", "package.json"), []byte(`{"name":"test-fixture"}`), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	rootComp := findComponent(model.Components, "node-red")
	if rootComp == nil {
		t.Fatal("expected root component 'node-red' to be discovered and retained")
	}
	if rootComp.Path != "." {
		t.Fatalf("expected rootComp path '.', got %q", rootComp.Path)
	}
}

func TestDiscoveryGoModuleVersionSuffix(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/charmbracelet/gum/v2\n\ngo 1.25\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Name != "gum" {
		t.Fatalf("model.Name = %q, want 'gum'", model.Name)
	}
	if len(model.Components) != 1 || model.Components[0].Name != "gum" {
		t.Fatalf("components = %+v, want single component named 'gum'", model.Components)
	}
}

func TestDiscoveryInheritsRootLockfilePackageManager(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"stack-root","private":true}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '9.0'\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "uv.lock"), []byte("version = 1\n"), 0o644)

	frontendDir := filepath.Join(root, "frontend")
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(`{"name":"frontend","scripts":{"dev":"vite"}}`), 0o644)

	backendDir := filepath.Join(root, "backend")
	if err := os.MkdirAll(filepath.Join(backendDir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(backendDir, "pyproject.toml"), []byte("[project]\nname = \"backend\"\ndependencies = [\"fastapi\"]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(backendDir, "app", "main.py"), []byte("from fastapi import FastAPI\napp = FastAPI()\n"), 0o644)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	fe := findComponent(model.Components, "frontend")
	if fe == nil || fe.PackageManager != "pnpm" {
		t.Fatalf("frontend = %+v, want PackageManager 'pnpm'", fe)
	}
	be := findComponent(model.Components, "backend")
	if be == nil || be.PackageManager != "uv" {
		t.Fatalf("backend = %+v, want PackageManager 'uv'", be)
	}
}

