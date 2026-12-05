package intelligence

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGoExecutionCandidateProviderPrefersWholePackage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/gum\n\ngo 1.26\n"), 0o644); err != nil { t.Fatal(err) }
	for _, name := range []string{"main.go", "gum.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("package main\n"), 0o644); err != nil { t.Fatal(err) }
	}
	candidates, err := (GoExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name:"gum", Language:"Go", Path:"."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 2 { t.Fatalf("candidates=%d, want 2", len(candidates)) }
	selected, err := SelectExecutionCandidate(context.Background(), candidates)
	if err != nil { t.Fatal(err) }
	if selected.Command != "go run ." { t.Fatalf("selected=%q, want go run .", selected.Command) }
}

func TestNodeExecutionCandidateProviderDoesNotInventStartScript(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"octo","scripts":{}}`), 0o644); err != nil { t.Fatal(err) }
	candidates, err := (NodeExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name:"octo", Language:"Node", Path:".", PackageManager:"npm"})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 0 { t.Fatalf("candidates=%d, want 0", len(candidates)) }
}

func TestSelectExecutionCandidateUsesDecisionProvider(t *testing.T) {
	selected, err := SelectExecutionCandidate(context.Background(), []ExecutionCandidate{
		{ID:"low", Command:"go run main.go", Confidence:0.7},
		{ID:"high", Command:"go run .", Confidence:0.9},
	})
	if err != nil { t.Fatal(err) }
	if selected.ID != "high" { t.Fatalf("selected=%q, want high", selected.ID) }
}

func TestPythonExecutionCandidateProviderUsesExplicitEntryEvidence(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"), []byte("[project]\nname = \"demo\"\n"), 0o644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte("print('hello')\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name:"demo", Language:"Python", Path:"."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 { t.Fatalf("candidates=%d, want 1", len(candidates)) }
	if candidates[0].Command != "python main.py" { t.Fatalf("command=%q, want python main.py", candidates[0].Command) }
}

func TestPythonExecutionCandidateProviderSupportsPackageMain(t *testing.T) {
	root := t.TempDir()
	pkg := filepath.Join(root, "demo")
	if err := os.Mkdir(pkg, 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(pkg, "__main__.py"), []byte("print('hello')\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name:"demo", Language:"Python", Path:"."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 { t.Fatalf("candidates=%d, want 1", len(candidates)) }
	if candidates[0].Command != "python -m demo" { t.Fatalf("command=%q, want python -m demo", candidates[0].Command) }
}

func TestPythonExecutionCandidateProviderUsesPackageManagerRunner(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pyproject.toml"), []byte("[project]\nname = \"demo\"\n"), 0644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "uv.lock"), []byte(""), 0644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "main.py"), []byte("print('hello')\n"), 0644); err != nil { t.Fatal(err) }

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name:"demo", Language:"Python", Path:".", PackageManager:"uv"})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 { t.Fatalf("candidates=%d, want 1", len(candidates)) }
	if candidates[0].Command != "uv run python main.py" { t.Fatalf("command=%q, want uv run python main.py", candidates[0].Command) }
}

func TestPythonExecutionCandidateProviderPipUsesVenvInterpreter(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "requirements.txt"), []byte("flask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app.py"), []byte("print('flask app')\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Pip with conventional main/app file
	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "demo", Language: "Python", Path: ".", PackageManager: "pip",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) < 1 {
		t.Fatalf("expected at least 1 candidate, got %d", len(candidates))
	}
	wantPrefix := ".venv/bin/"
	if runtime.GOOS == "windows" {
		wantPrefix = `.venv\Scripts\`
	}
	wantCmd := wantPrefix + "python app.py"
	if candidates[0].Command != wantCmd {
		t.Fatalf("command=%q, want %q", candidates[0].Command, wantCmd)
	}

	// 2. Pip with Flask framework
	flaskCandidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "demo", Language: "Python", Path: ".", PackageManager: "pip", Framework: "Flask",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFlask := wantPrefix + "python -m flask run"
	foundFlask := false
	for _, c := range flaskCandidates {
		if c.Command == wantFlask {
			foundFlask = true
			break
		}
	}
	if !foundFlask {
		t.Fatalf("expected flask command %q in candidates: %+v", wantFlask, flaskCandidates)
	}

	// 3. Pip with FastAPI
	fastapiCandidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "demo", Language: "Python", Path: ".", PackageManager: "pip", Framework: "FastAPI",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFastAPI := wantPrefix + "python -m uvicorn app:app"
	foundFastAPI := false
	for _, c := range fastapiCandidates {
		if c.Command == wantFastAPI {
			foundFastAPI = true
			break
		}
	}
	if !foundFastAPI {
		t.Fatalf("expected fastapi command %q in candidates: %+v", wantFastAPI, fastapiCandidates)
	}

	// 4. Poetry and Pipenv runners remain unchanged
	poetryCandidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "demo", Language: "Python", Path: ".", PackageManager: "poetry",
	})
	if err != nil {
		t.Fatal(err)
	}
	if poetryCandidates[0].Command != "poetry run python app.py" {
		t.Fatalf("poetry command=%q, want poetry run python app.py", poetryCandidates[0].Command)
	}

	pipenvCandidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "demo", Language: "Python", Path: ".", PackageManager: "pipenv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pipenvCandidates[0].Command != "pipenv run python app.py" {
		t.Fatalf("pipenv command=%q, want pipenv run python app.py", pipenvCandidates[0].Command)
	}
}



func TestRustExecutionCandidateProviderUsesCargoRun(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\nname = \"demo\"\n"), 0o644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "src", "main.rs"), []byte("fn main() {}\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (RustExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Rust", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "cargo run" {
		t.Fatalf("candidates=%+v", candidates)
	}
}

func TestRustExecutionCandidateProviderUsesCargoBin(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "bin"), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "src", "bin", "worker.rs"), []byte("fn main() {}\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (RustExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Rust", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "cargo run --bin worker" {
		t.Fatalf("candidates=%+v", candidates)
	}
}


func TestJavaExecutionCandidateProviderUsesMavenSpringBoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pom.xml"), []byte("<plugin>spring-boot-maven-plugin</plugin>"), 0o644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "mvnw"), []byte("#!/bin/sh\n"), 0o755); err != nil { t.Fatal(err) }

	candidates, err := (JavaExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Java", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "./mvnw spring-boot:run" {
		t.Fatalf("candidates=%+v", candidates)
	}
}

func TestJavaExecutionCandidateProviderUsesGradleApplication(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "build.gradle"), []byte("plugins { id 'application' }"), 0o644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "gradlew"), []byte("#!/bin/sh\n"), 0o755); err != nil { t.Fatal(err) }

	candidates, err := (JavaExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Java", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "./gradlew run" {
		t.Fatalf("candidates=%+v", candidates)
	}
}


func TestRubyExecutionCandidateProviderUsesRailsExecutable(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Gemfile"), []byte("source 'https://rubygems.org'\n"), 0o644); err != nil { t.Fatal(err) }
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "bin", "rails"), []byte("#!/usr/bin/env ruby\n"), 0o755); err != nil { t.Fatal(err) }

	candidates, err := (RubyExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Ruby", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "bin/rails server" {
		t.Fatalf("candidates=%+v", candidates)
	}
}

func TestRubyExecutionCandidateProviderUsesMainRuby(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Gemfile"), []byte("source 'https://rubygems.org'\n"), 0o644); err != nil { t.Fatal(err) }
	if err := os.WriteFile(filepath.Join(root, "main.rb"), []byte("puts 'hello'\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (RubyExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Ruby", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 1 || candidates[0].Command != "bundle exec ruby main.rb" {
		t.Fatalf("candidates=%+v", candidates)
	}
}

func TestRubyExecutionCandidateProviderRequiresGemfile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.rb"), []byte("puts 'hello'\n"), 0o644); err != nil { t.Fatal(err) }

	candidates, err := (RubyExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{Name: "demo", Language: "Ruby", Path: "."})
	if err != nil { t.Fatal(err) }
	if len(candidates) != 0 {
		t.Fatalf("candidates=%+v, want none", candidates)
	}
}

func TestPythonExecutionCandidateProviderFlaskMicroblog(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "requirements.txt"), []byte("flask\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "microblog.py"), []byte("from app import app\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".flaskenv"), []byte("FLASK_APP=microblog.py\n"), 0o644)

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "microblog", Language: "Python", Path: ".", Framework: "Flask",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) == 0 {
		t.Fatal("expected at least one candidate for microblog")
	}
	foundFlaskRun := false
	for _, c := range candidates {
		if c.Command == "python -m flask run" || c.Command == "flask run" {
			foundFlaskRun = true
			break
		}
	}
	if !foundFlaskRun {
		t.Fatalf("expected flask run candidate, got: %+v", candidates)
	}
}

func TestPythonExecutionCandidateProviderAutoapp(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "Pipfile"), []byte("[packages]\nflask = \"*\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "autoapp.py"), []byte("print('autoapp')\n"), 0o644)

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "flask-app", Language: "Python", Path: ".", Framework: "Flask", PackageManager: "pipenv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) == 0 {
		t.Fatal("expected at least one candidate for autoapp")
	}
	found := false
	for _, c := range candidates {
		if c.Command == "pipenv run flask --app autoapp run" || c.Command == "pipenv run python autoapp.py" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected pipenv run candidate, got: %+v", candidates)
	}
}

func TestPythonExecutionCandidateProviderProcfile(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "requirements.txt"), []byte("gunicorn\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "Procfile"), []byte("web: gunicorn myapp:app\n"), 0o644)

	candidates, err := (PythonExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "myapp", Language: "Python", Path: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	foundProcfile := false
	for _, c := range candidates {
		if c.ID == "python.procfile" && c.Command == "gunicorn myapp:app" {
			foundProcfile = true
			break
		}
	}
	if !foundProcfile {
		t.Fatalf("expected procfile candidate, got: %+v", candidates)
	}
}

func TestGoExecutionCandidateProviderRootAppGo(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/gotify\n\ngo 1.26\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "app.go"), []byte("package main\nfunc main() {}\n"), 0o644)

	candidates, err := (GoExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "gotify", Language: "Go", Path: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) == 0 {
		t.Fatal("expected at least one candidate for Go root app.go")
	}
	foundAppGo := false
	for _, c := range candidates {
		if c.Command == "go run app.go" || c.Command == "go run ." {
			foundAppGo = true
			break
		}
	}
	if !foundAppGo {
		t.Fatalf("expected go run candidate for app.go, got: %+v", candidates)
	}
}

func TestGoExecutionCandidateProviderNestedNonMainFileWithBlockLicenseHeader(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/headlamp/backend\n\ngo 1.24\n"), 0o644)
	cmdDir := filepath.Join(root, "cmd")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	licenseHeader := "/*\nCopyright 2025 The Authors.\nLicensed under the Apache License, Version 2.0.\n*/\n\npackage main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(cmdDir, "server.go"), []byte(licenseHeader), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "helpers.go"), []byte("package main\n\nfunc helper() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	candidates, err := (GoExecutionCandidateProvider{}).Candidates(context.Background(), root, Component{
		Name: "backend", Language: "Go", Path: ".",
	})
	if err != nil {
		t.Fatal(err)
	}
	matches := 0
	for _, c := range candidates {
		if c.Command == "go run ./cmd" && c.Kind == "application" {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("expected exactly 1 application candidate 'go run ./cmd', got %d: %+v", matches, candidates)
	}
}

