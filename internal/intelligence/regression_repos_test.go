package intelligence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRegression_NextJSAppRouter(t *testing.T) {
	root := t.TempDir()
	packageJSON := `{
  "name": "nextjs-app",
  "version": "0.1.0",
  "scripts": {
    "dev": "next dev -p 3000",
    "build": "next build",
    "start": "next start -p 3000"
  },
  "dependencies": {
    "next": "14.2.0",
    "react": "^18",
    "react-dom": "^18"
  }
}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '6.0'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "next.config.mjs"), []byte("export default {};\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Node" {
		t.Fatalf("Language = %q, want 'Node'", model.Language)
	}
	if model.PackageManager != "pnpm" {
		t.Fatalf("PackageManager = %q, want 'pnpm'", model.PackageManager)
	}
	if model.Framework != "Next.js" {
		t.Fatalf("Framework = %q, want 'Next.js'", model.Framework)
	}
	if model.RunCommand != "pnpm start" && model.RunCommand != "next dev" && model.RunCommand != "pnpm dev" {
		t.Fatalf("RunCommand = %q, want 'pnpm start' or 'next dev'", model.RunCommand)
	}
	if model.Port != 3000 {
		t.Fatalf("Port = %d, want 3000", model.Port)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected non-empty plan steps")
	}

	traces := BuildDecisionTrace(model, plan)
	if len(traces) == 0 {
		t.Fatal("expected decision traces")
	}
}

func TestRegression_FastAPIPoetry(t *testing.T) {
	root := t.TempDir()
	pyproject := `[tool.poetry]
name = "fastapi-service"
version = "0.1.0"
description = "FastAPI Service"
authors = ["Acme <dev@acme.org>"]

[tool.poetry.dependencies]
python = "^3.11"
fastapi = "^0.110.0"
uvicorn = "^0.28.0"
`
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"), []byte(pyproject), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "poetry.lock"), []byte("# poetry lock\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "app"), 0755)
	if err := os.WriteFile(filepath.Join(root, "app", "main.py"), []byte("from fastapi import FastAPI\napp = FastAPI()\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Python" {
		t.Fatalf("Language = %q, want 'Python'", model.Language)
	}
	if model.PackageManager != "poetry" {
		t.Fatalf("PackageManager = %q, want 'poetry'", model.PackageManager)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected plan steps")
	}
}

func TestRegression_GoWorkspaceMicroservicesWithCompose(t *testing.T) {
	root := t.TempDir()
	goWork := `go 1.24
use (
	./services/api
	./services/worker
)
`
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte(goWork), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. API service
	apiPort := freeTestPort(t)
	_ = os.MkdirAll(filepath.Join(root, "services", "api"), 0755)
	if err := os.WriteFile(filepath.Join(root, "services", "api", "go.mod"), []byte("module example.com/api\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	apiMain := fmt.Sprintf("package main\nimport \"net/http\"\nfunc main() { http.ListenAndServe(\":%d\", nil) }\n", apiPort)
	if err := os.WriteFile(filepath.Join(root, "services", "api", "main.go"), []byte(apiMain), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Worker service
	_ = os.MkdirAll(filepath.Join(root, "services", "worker"), 0755)
	if err := os.WriteFile(filepath.Join(root, "services", "worker", "go.mod"), []byte("module example.com/worker\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "services", "worker", "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. Compose file
	composeYAML := `services:
  postgres:
    image: postgres:16-alpine
    ports:
      - "5432:5432"
  redis:
    image: redis:7-alpine
    ports:
      - "6379:6379"
`
	if err := os.WriteFile(filepath.Join(root, "compose.yml"), []byte(composeYAML), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if !model.Monorepo {
		t.Fatal("expected model to be recognized as monorepo")
	}
	if len(model.Components) < 2 {
		t.Fatalf("expected at least 2 components, got %d", len(model.Components))
	}
	if len(model.Services) != 2 {
		t.Fatalf("expected 2 compose services, got %d", len(model.Services))
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	// Verify compose services are provisioned and dependencies ordered
	hasServiceStep := false
	for _, step := range plan.Steps {
		if step.Phase == PhaseProvision {
			hasServiceStep = true
			break
		}
	}
	if !hasServiceStep {
		t.Fatal("expected PhaseProvision step for compose infrastructure services")
	}
}

func TestRegression_GoWorkspaceNestedCommands(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "go.work", "go 1.25\nuse (\n\t./services/api\n\t./services/jobs\n)\n")
	writeTestFile(t, root, "services/api/go.mod", "module example.com/api\n\ngo 1.25\n")
	writeTestFile(t, root, "services/api/cmd/server/main.go", "package main\nfunc main() {}\n")
	writeTestFile(t, root, "services/jobs/go.mod", "module example.com/jobs\n\ngo 1.25\n")
	writeTestFile(t, root, "services/jobs/cmd/worker/main.go", "package main\nfunc main() {}\n")

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if !model.Monorepo || len(model.Components) != 2 {
		t.Fatalf("expected two workspace modules, got monorepo=%t components=%+v", model.Monorepo, model.Components)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"api": "server", "jobs": "worker"}
	for _, step := range plan.Steps {
		if step.Phase != PhaseStart {
			continue
		}
		cmd, ok := want[step.Component]
		if !ok {
			t.Fatalf("unexpected or duplicate start for %q", step.Component)
		}
		dir := filepath.Join(root, "services", step.Component)
		if step.WorkDir != dir || step.Command != "go run ./cmd/"+cmd {
			t.Errorf("%s: got %q in %q, want go run ./cmd/%s in %q", step.Component, step.Command, step.WorkDir, cmd, dir)
		}
		delete(want, step.Component)
	}
	if len(want) != 0 {
		t.Errorf("missing workspace starts: %v", want)
	}
}

func TestRegression_RustAxumCargoWorkspace(t *testing.T) {
	root := t.TempDir()
	cargoWorkspace := `[workspace]
members = [
    "crates/server",
    "crates/worker",
]
`
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte(cargoWorkspace), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Cargo.lock"), []byte("# lock\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Crates
	_ = os.MkdirAll(filepath.Join(root, "crates", "server", "src"), 0755)
	if err := os.WriteFile(filepath.Join(root, "crates", "server", "Cargo.toml"), []byte("[package]\nname = \"server\"\nversion = \"0.1.0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "crates", "server", "src", "main.rs"), []byte("fn main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_ = os.MkdirAll(filepath.Join(root, "crates", "worker", "src"), 0755)
	if err := os.WriteFile(filepath.Join(root, "crates", "worker", "Cargo.toml"), []byte("[package]\nname = \"worker\"\nversion = \"0.1.0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "crates", "worker", "src", "main.rs"), []byte("fn main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Rust" {
		t.Fatalf("Language = %q, want 'Rust'", model.Language)
	}
	if model.PackageManager != "cargo" {
		t.Fatalf("PackageManager = %q, want 'cargo'", model.PackageManager)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected plan steps")
	}
}

func TestRegression_SpringBootGradle(t *testing.T) {
	root := t.TempDir()
	buildGradle := `plugins {
    id 'org.springframework.boot' version '3.2.0'
    id 'io.spring.dependency-management' version '1.1.4'
    id 'java'
}
group = 'com.example'
version = '0.0.1-SNAPSHOT'
`
	if err := os.WriteFile(filepath.Join(root, "build.gradle"), []byte(buildGradle), 0644); err != nil {
		t.Fatal(err)
	}
	springPort := freeTestPort(t)
	_ = os.MkdirAll(filepath.Join(root, "src", "main", "resources"), 0755)
	if err := os.WriteFile(filepath.Join(root, "src", "main", "resources", "application.properties"), []byte(fmt.Sprintf("server.port=%d\n", springPort)), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "src", "main", "java", "com", "example", "demo"), 0755)
	if err := os.WriteFile(filepath.Join(root, "src", "main", "java", "com", "example", "demo", "DemoApp.java"), []byte("package com.example.demo;\npublic class DemoApp {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Java" {
		t.Fatalf("Language = %q, want 'Java'", model.Language)
	}
	if model.Port != springPort {
		t.Fatalf("Port = %d, want %d", model.Port, springPort)
	}
}

func TestRegression_RailsRuby(t *testing.T) {
	root := t.TempDir()
	gemfile := `source 'https://rubygems.org'
gem 'rails', '~> 7.1'
gem 'puma', '>= 5.0'
`
	if err := os.WriteFile(filepath.Join(root, "Gemfile"), []byte(gemfile), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "bin"), 0755)
	if err := os.WriteFile(filepath.Join(root, "bin", "rails"), []byte("#!/usr/bin/env ruby\n"), 0755); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Ruby" {
		t.Fatalf("Language = %q, want 'Ruby'", model.Language)
	}
	if model.RunCommand != "bin/rails server" {
		t.Fatalf("RunCommand = %q, want 'bin/rails server'", model.RunCommand)
	}
}

func TestRegression_PhoenixElixir(t *testing.T) {
	root := t.TempDir()
	mixContent := `defmodule MyApp.MixProject do
  use Mix.Project
  def project do
    [app: :my_app, version: "0.1.0"]
  end
  defp deps do
    [{:phoenix, "~> 1.7"}]
  end
end
`
	if err := os.WriteFile(filepath.Join(root, "mix.exs"), []byte(mixContent), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mix.lock"), []byte("%{}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Elixir" {
		t.Fatalf("Language = %q, want 'Elixir'", model.Language)
	}
	if model.RunCommand != "mix phx.server" {
		t.Fatalf("RunCommand = %q, want 'mix phx.server'", model.RunCommand)
	}
	if model.Port != 4000 {
		t.Fatalf("Port = %d, want 4000 (Phoenix default)", model.Port)
	}
}

func TestRegression_LaravelPHP(t *testing.T) {
	root := t.TempDir()
	composerJSON := `{
  "name": "laravel/laravel",
  "require": {
    "php": "^8.2",
    "laravel/framework": "^11.0"
  }
}`
	if err := os.WriteFile(filepath.Join(root, "composer.json"), []byte(composerJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "artisan"), []byte("#!/usr/bin/env php\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "composer.lock"), []byte("{}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "PHP" {
		t.Fatalf("Language = %q, want 'PHP'", model.Language)
	}
	if model.RunCommand != "php artisan serve" {
		t.Fatalf("RunCommand = %q, want 'php artisan serve'", model.RunCommand)
	}
}

func TestRegression_RepoWithStrategyOverrides(t *testing.T) {
	root := t.TempDir()
	packageJSON := `{
  "name": "custom-service",
  "scripts": {
    "start": "node index.js"
  }
}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}

	octoYAML := `spec: octo.dev/v1
components:
  custom-service:
    run_command: "node custom_entrypoint.js --port 8088"
    port: 8088
verification:
  - component: custom-service
    kind: http
    path: /health
    expected_status: 200
`
	if err := os.WriteFile(filepath.Join(root, ".octo.yaml"), []byte(octoYAML), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.RunCommand != "node custom_entrypoint.js --port 8088" {
		t.Fatalf("RunCommand = %q, want custom override", model.RunCommand)
	}
	if model.Port != 8088 {
		t.Fatalf("Port = %d, want 8088", model.Port)
	}
	if len(model.CustomVerification) != 1 || model.CustomVerification[0].Path != "/health" {
		t.Fatalf("unexpected custom verification: %+v", model.CustomVerification)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	checks := BuildVerificationChecks(model, plan)

	hasHTTPCheck := false
	for _, c := range checks {
		if c.Kind == VerificationHTTP && c.Path == "/health" {
			hasHTTPCheck = true
			break
		}
	}
	if !hasHTTPCheck {
		t.Fatal("expected VerificationHTTP check in plan checks")
	}
}

func TestRegression_FullStackFastAPITemplate(t *testing.T) {
	root := t.TempDir()

	// 1. Root Docker Compose with backing database service and local builds
	composeYAML := `services:
  db:
    image: postgres:15-alpine
    ports:
      - "5432:5432"
    environment:
      - POSTGRES_DB=app
      - POSTGRES_USER=postgres
      - POSTGRES_PASSWORD=changethis
  backend:
    build:
      context: ./backend
    ports:
      - "8000:8000"
    environment:
      - POSTGRES_SERVER=db
  frontend:
    build:
      context: ./frontend
    ports:
      - "5173:5173"
`
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yml"), []byte(composeYAML), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Python FastAPI backend
	backendDir := filepath.Join(root, "backend")
	_ = os.MkdirAll(filepath.Join(backendDir, "app"), 0755)
	pyproject := `[tool.poetry]
name = "backend"
version = "0.1.0"
description = "FastAPI Backend"

[tool.poetry.dependencies]
python = "^3.11"
fastapi = "^0.110.0"
uvicorn = "^0.28.0"
`
	if err := os.WriteFile(filepath.Join(backendDir, "pyproject.toml"), []byte(pyproject), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backendDir, "poetry.lock"), []byte("# poetry lock\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backendDir, "app", "main.py"), []byte("from fastapi import FastAPI\napp = FastAPI()\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. React / Vite frontend
	frontendDir := filepath.Join(root, "frontend")
	_ = os.MkdirAll(filepath.Join(frontendDir, "src"), 0755)
	packageJSON := `{
  "name": "frontend",
  "private": true,
  "version": "0.0.0",
  "scripts": {
    "dev": "vite",
    "build": "vite build"
  },
  "dependencies": {
    "react": "^18.2.0",
    "react-dom": "^18.2.0"
  }
}`
	if err := os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "package-lock.json"), []byte(`{"lockfileVersion": 3}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "index.html"), []byte("<!DOCTYPE html><html><body><div id='root'></div></body></html>"), 0644); err != nil {
		t.Fatal(err)
	}

	// 4. Environment template
	envContent := `POSTGRES_SERVER=db
POSTGRES_USER=postgres
POSTGRES_PASSWORD=changethis
POSTGRES_DB=app
`
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte(envContent), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if !model.Monorepo && len(model.Components) < 2 {
		t.Fatalf("expected multi-component discovery, got components: %d", len(model.Components))
	}

	var foundBackend, foundFrontend bool
	for _, c := range model.Components {
		if strings.Contains(c.Name, "backend") && c.Language == "Python" {
			foundBackend = true
		}
		if strings.Contains(c.Name, "frontend") && c.Language == "Node" {
			foundFrontend = true
		}
	}
	if !foundBackend {
		t.Errorf("backend (Python) component not found in components: %+v", model.Components)
	}
	if !foundFrontend {
		t.Errorf("frontend (Node) component not found in components: %+v", model.Components)
	}

	if len(model.Services) == 0 {
		t.Fatal("expected at least 1 compose service (db) to be discovered")
	}
	var foundDB bool
	for _, s := range model.Services {
		if s.Name == "db" {
			foundDB = true
			break
		}
	}
	if !foundDB {
		t.Errorf("expected 'db' service in model.Services: %+v", model.Services)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected non-empty plan steps")
	}
}

func TestRegression_HeadlampBackendFrontend(t *testing.T) {
	root := t.TempDir()

	// 1. Backend in Go
	backendDir := filepath.Join(root, "backend")
	_ = os.MkdirAll(filepath.Join(backendDir, "cmd", "server"), 0755)
	goMod := `module github.com/headlamp-k8s/headlamp/backend

go 1.22
`
	if err := os.WriteFile(filepath.Join(backendDir, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatal(err)
	}
	backendPort := freeTestPort(t)
	serverMain := fmt.Sprintf(`package main
import (
	"fmt"
	"net/http"
)
func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "headlamp") })
	_ = http.ListenAndServe(":%d", nil)
}
`, backendPort)
	if err := os.WriteFile(filepath.Join(backendDir, "cmd", "server", "main.go"), []byte(serverMain), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Frontend in TypeScript / React
	frontendDir := filepath.Join(root, "frontend")
	_ = os.MkdirAll(filepath.Join(frontendDir, "src"), 0755)
	packageJSON := `{
  "name": "headlamp-frontend",
  "version": "0.24.0",
  "scripts": {
    "start": "react-scripts start",
    "build": "react-scripts build"
  },
  "dependencies": {
    "react": "^18.2.0"
  }
}`
	if err := os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "package-lock.json"), []byte(`{"lockfileVersion": 3}`), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if len(model.Components) < 2 {
		t.Fatalf("expected at least 2 components (backend, frontend), got %d", len(model.Components))
	}

	var hasGoBackend, hasNodeFrontend bool
	for _, c := range model.Components {
		if strings.Contains(c.Name, "backend") && c.Language == "Go" {
			hasGoBackend = true
		}
		if strings.Contains(c.Name, "frontend") && c.Language == "Node" {
			hasNodeFrontend = true
		}
	}
	if !hasGoBackend {
		t.Errorf("expected Go backend component, got: %+v", model.Components)
	}
	if !hasNodeFrontend {
		t.Errorf("expected Node frontend component, got: %+v", model.Components)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected non-empty plan steps")
	}
}

func TestRegression_TurborepoAppsPackages(t *testing.T) {
	root := t.TempDir()

	// Root package.json with workspaces
	rootPkg := `{
  "name": "my-turborepo",
  "private": true,
  "workspaces": [
    "apps/*",
    "packages/*"
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(rootPkg), 0644); err != nil {
		t.Fatal(err)
	}
	turboJSON := `{
  "$schema": "https://turbo.build/schema.json",
  "pipeline": {
    "build": {
      "dependsOn": ["^build"]
    },
    "dev": {
      "cache": false,
      "persistent": true
    }
  }
}`
	if err := os.WriteFile(filepath.Join(root, "turbo.json"), []byte(turboJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pnpm-lock.yaml"), []byte("lockfileVersion: '6.0'\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Runnable Web App in apps/web
	webDir := filepath.Join(root, "apps", "web")
	_ = os.MkdirAll(webDir, 0755)
	webPkg := `{
  "name": "web",
  "version": "1.0.0",
  "scripts": {
    "dev": "next dev -p 3000",
    "build": "next build",
    "start": "next start"
  },
  "dependencies": {
    "next": "14.2.0",
    "react": "^18"
  }
}`
	if err := os.WriteFile(filepath.Join(webDir, "package.json"), []byte(webPkg), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "next.config.mjs"), []byte("export default {};\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Shared Library in packages/db (non-runnable, build only)
	dbDir := filepath.Join(root, "packages", "db")
	_ = os.MkdirAll(filepath.Join(dbDir, "prisma"), 0755)
	dbPkg := `{
  "name": "@repo/db",
  "version": "1.0.0",
  "scripts": {
    "build": "prisma generate"
  }
}`
	if err := os.WriteFile(filepath.Join(dbDir, "package.json"), []byte(dbPkg), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, "prisma", "schema.prisma"), []byte("datasource db { provider = \"postgresql\" url = env(\"DATABASE_URL\") }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if !model.Monorepo {
		t.Fatal("expected model to be detected as monorepo")
	}

	var foundWebApp, foundDBLib bool
	for _, c := range model.Components {
		if c.Name == "web" {
			foundWebApp = true
			if c.Role != "application" {
				t.Errorf("web component role = %q, want 'application'", c.Role)
			}
		}
		if c.Name == "@repo/db" || c.Name == "db" {
			foundDBLib = true
			if c.Role != "library" {
				t.Errorf("db package role = %q, want 'library'", c.Role)
			}
		}
	}
	if !foundWebApp {
		t.Errorf("expected 'web' application component in: %+v", model.Components)
	}
	if !foundDBLib {
		t.Errorf("expected 'db' library component in: %+v", model.Components)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected non-empty plan steps")
	}
}

func TestRegression_PocketBaseCmdLayout(t *testing.T) {
	root := t.TempDir()

	goMod := `module github.com/pocketbase/pocketbase

go 1.24
`
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatal(err)
	}

	// Pocketbase entrypoint in cmd/pocketbase/main.go
	_ = os.MkdirAll(filepath.Join(root, "cmd", "pocketbase"), 0755)
	mainCode := `package main

import (
	"log"
	"net/http"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {})
	log.Println("Starting PocketBase...")
	_ = http.ListenAndServe(":8090", nil)
}
`
	if err := os.WriteFile(filepath.Join(root, "cmd", "pocketbase", "main.go"), []byte(mainCode), 0644); err != nil {
		t.Fatal(err)
	}

	// Also include examples/base/main.go to test multiple nested packages
	_ = os.MkdirAll(filepath.Join(root, "examples", "base"), 0755)
	if err := os.WriteFile(filepath.Join(root, "examples", "base", "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	if model.Language != "Go" {
		t.Fatalf("Language = %q, want 'Go'", model.Language)
	}

	// Should discover application execution command targeting cmd/pocketbase
	if !strings.Contains(model.RunCommand, "cmd/pocketbase") {
		t.Fatalf("RunCommand = %q, expected to target cmd/pocketbase entry point", model.RunCommand)
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected non-empty plan steps")
	}
}

func TestRegression_CalcomDanglingEnvSymlink(t *testing.T) {
	root := t.TempDir()

	// 1. Root package.json
	packageJSON := `{
  "name": "calcom-monorepo",
  "private": true,
  "workspaces": [
    "apps/*",
    "packages/*"
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(packageJSON), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. Root .env.example
	if err := os.WriteFile(filepath.Join(root, ".env.example"), []byte("DATABASE_URL=\"postgresql://postgres:@localhost:5432/calcom\"\nNEXTAUTH_SECRET=\"secret\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. apps/web
	webDir := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(webDir, 0755); err != nil {
		t.Fatal(err)
	}
	webPkg := `{
  "name": "@calcom/web",
  "version": "1.0.0",
  "scripts": {
    "dev": "next dev",
    "build": "next build"
  },
  "dependencies": {
    "@calcom/prisma": "workspace:*"
  }
}`
	if err := os.WriteFile(filepath.Join(webDir, "package.json"), []byte(webPkg), 0644); err != nil {
		t.Fatal(err)
	}

	// 4. packages/prisma with dangling symlink .env -> ../../.env
	prismaDir := filepath.Join(root, "packages", "prisma")
	if err := os.MkdirAll(prismaDir, 0755); err != nil {
		t.Fatal(err)
	}
	prismaPkg := `{
  "name": "@calcom/prisma",
  "version": "1.0.0"
}`
	if err := os.WriteFile(filepath.Join(prismaDir, "package.json"), []byte(prismaPkg), 0644); err != nil {
		t.Fatal(err)
	}

	symlinkPath := filepath.Join(prismaDir, ".env")
	if err := os.Symlink("../../.env", symlinkPath); err != nil {
		t.Skipf("skipping symlink test on unsupported platform: %v", err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatalf("Analyze failed on dangling symlink: %v", err)
	}

	if len(model.Components) < 2 {
		t.Fatalf("expected at least 2 components, got %d", len(model.Components))
	}

	plan, err := (DeterministicPlanner{}).Plan(context.Background(), model)
	if err != nil {
		t.Fatalf("Plan failed on dangling symlink: %v", err)
	}
	if len(plan.Steps) == 0 {
		t.Fatal("expected execution plan steps")
	}
}
