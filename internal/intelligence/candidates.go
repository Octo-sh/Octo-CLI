package intelligence

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type ExecutionCandidate struct {
	Kind string `json:"kind,omitempty" yaml:"kind,omitempty"`
	ID string `json:"id" yaml:"id"`
	Command string `json:"command" yaml:"command"`
	Confidence float64 `json:"confidence" yaml:"confidence"`
	Evidence []Evidence `json:"evidence,omitempty" yaml:"evidence,omitempty"`
}

type CandidateProvider interface {
	Name() string
	Supports(component Component) bool
	Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error)
}

// CandidateProviderRegistry provides an extensible registry for CandidateProviders.
type CandidateProviderRegistry struct {
	mu        sync.RWMutex
	providers []CandidateProvider
}

// NewCandidateProviderRegistry initializes a candidate provider registry with built-in ecosystem providers.
func NewCandidateProviderRegistry() *CandidateProviderRegistry {
	return &CandidateProviderRegistry{
		providers: []CandidateProvider{
			GoExecutionCandidateProvider{},
			NodeExecutionCandidateProvider{},
			PythonExecutionCandidateProvider{},
			JavaExecutionCandidateProvider{},
			RubyExecutionCandidateProvider{},
			RustExecutionCandidateProvider{},
			PHPExecutionCandidateProvider{},
			ElixirExecutionCandidateProvider{},
			DotnetExecutionCandidateProvider{},
			SwiftExecutionCandidateProvider{},
			KotlinExecutionCandidateProvider{},
		},
	}
}

var defaultCandidateProviderRegistry = NewCandidateProviderRegistry()

// DefaultCandidateProviderRegistry returns the shared global candidate provider registry.
func DefaultCandidateProviderRegistry() *CandidateProviderRegistry {
	return defaultCandidateProviderRegistry
}

// RegisterCandidateProvider registers a new candidate provider into the default registry.
func RegisterCandidateProvider(p CandidateProvider) {
	defaultCandidateProviderRegistry.Register(p)
}

// Register adds or updates a candidate provider in the registry.
func (r *CandidateProviderRegistry) Register(p CandidateProvider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.providers {
		if strings.EqualFold(existing.Name(), p.Name()) {
			r.providers[i] = p
			return
		}
	}
	r.providers = append(r.providers, p)
}

// Providers returns a copy of registered candidate providers.
func (r *CandidateProviderRegistry) Providers() []CandidateProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CandidateProvider, len(r.providers))
	copy(out, r.providers)
	return out
}

type ExecutionCandidateProviders struct { providers []CandidateProvider }

func NewExecutionCandidateProviders() ExecutionCandidateProviders {
	return ExecutionCandidateProviders{providers: defaultCandidateProviderRegistry.Providers()}
}

func (p ExecutionCandidateProviders) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	var candidates []ExecutionCandidate
	for _, provider := range p.providers {
		if !provider.Supports(component) { continue }
		found, err := provider.Candidates(ctx, root, component)
		if err != nil { return nil, fmt.Errorf("%s candidate provider: %w", provider.Name(), err) }
		candidates = append(candidates, found...)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Confidence != candidates[j].Confidence { return candidates[i].Confidence > candidates[j].Confidence }
		return candidates[i].ID < candidates[j].ID
	})
	return candidates, nil
}

func SelectExecutionCandidate(ctx context.Context, candidates []ExecutionCandidate) (ExecutionCandidate, error) {
	return SelectExecutionCandidateWithProvider(ctx, candidates, OptionalDecisionProvider())
}

func SelectExecutionCandidateWithProvider(ctx context.Context, candidates []ExecutionCandidate, provider DecisionProvider) (ExecutionCandidate, error) {
	decisionCandidates := primaryExecutionCandidates(candidates)
	if provider != nil {
		if p, ok := provider.(interface{ IncludeNonPrimaryCandidates() bool }); ok && p.IncludeNonPrimaryCandidates() {
			decisionCandidates = candidates
		}
	}
	options := make([]DecisionOption, 0, len(decisionCandidates))
	for _, candidate := range decisionCandidates {
		if strings.TrimSpace(candidate.ID) == "" || strings.TrimSpace(candidate.Command) == "" { continue }
		options = append(options, DecisionOption{Kind: candidate.Kind, ID: candidate.ID, Value: candidate.Command, Confidence: candidate.Confidence, Evidence: candidate.Evidence})
	}
	if len(options) == 0 { return ExecutionCandidate{}, fmt.Errorf("no primary application candidates") }
	if provider == nil { provider = DeterministicDecisionProvider{} }
	result, err := provider.Decide(ctx, DecisionRequest{Name: "run_command", Options: options})
	if err != nil { return ExecutionCandidate{}, err }
	for _, candidate := range candidates {
		if candidate.ID == result.OptionID { return candidate, nil }
	}
	return ExecutionCandidate{}, fmt.Errorf("selected candidate %q was not found", result.OptionID)
}

type GoExecutionCandidateProvider struct{}

func (GoExecutionCandidateProvider) Name() string { return "go" }
func (GoExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Go" }

func (GoExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	entries, err := os.ReadDir(componentRoot)
	if err != nil { return nil, err }

	hasMain := false
	mainFile := "main.go"
	goFiles := 0
	for _, entry := range entries {
		if entry.IsDir() { continue }
		name := entry.Name()
		if filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") { continue }
		goFiles++
		if name == "main.go" {
			hasMain = true
			mainFile = name
		} else if !hasMain {
			data, err := os.ReadFile(filepath.Join(componentRoot, name))
			if err == nil {
				text := string(data)
				if strings.HasPrefix(strings.TrimSpace(text), "package main") || strings.Contains(text, "\npackage main") {
					hasMain = true
					mainFile = name
				}
			}
		}
	}

	candidates := make([]ExecutionCandidate, 0, 8)
	if hasMain {
		candidates = append(candidates, ExecutionCandidate{
			Kind: "application", ID: "go.main-file", Command: "go run " + mainFile, Confidence: 0.78,
			Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, mainFile)), Detail: "A Go main package entry file exists.", Strength: 0.78}},
		})
	}
	if hasMain && goFiles > 1 {
		candidates = append(candidates, ExecutionCandidate{
			Kind: "application", ID: "go.package", Command: "go run .", Confidence: 0.96,
			Evidence: []Evidence{
				{Kind: EvidenceConfig, Path: filepath.ToSlash(component.Path), Detail: "The component contains multiple non-test Go files; run the complete package so sibling files are compiled together.", Strength: 0.96},
				{Kind: EvidenceSignalFile, Path: filepath.ToSlash(filepath.Join(component.Path, "go.mod")), Detail: "The component is a Go module.", Strength: 0.95},
			},
		})
	}

	nested, err := discoverNestedGoEntryPoints(ctx, componentRoot, component.Path)
	if err != nil { return nil, err }
	candidates = append(candidates, nested...)

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Confidence != candidates[j].Confidence { return candidates[i].Confidence > candidates[j].Confidence }
		return candidates[i].ID < candidates[j].ID
	})
	return candidates, nil
}

func discoverNestedGoEntryPoints(ctx context.Context, componentRoot, componentPath string) ([]ExecutionCandidate, error) {
	candidates := make([]ExecutionCandidate, 0)
	seenDirs := make(map[string]int)
	const maxDepth = 3

	err := filepath.WalkDir(componentRoot, func(path string, entry os.DirEntry, err error) error {
		if err != nil { return err }
		if err := ctx.Err(); err != nil { return err }
		if path == componentRoot { return nil }

		rel, err := filepath.Rel(componentRoot, path)
		if err != nil { return err }
		depth := strings.Count(filepath.ToSlash(rel), "/") + 1

		if entry.IsDir() {
			name := entry.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" || name == "testdata" || strings.HasSuffix(name, "_testdata") || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if depth > maxDepth { return filepath.SkipDir }
			return nil
		}
		if depth > maxDepth || filepath.Ext(entry.Name()) != ".go" || strings.HasSuffix(entry.Name(), "_test.go") { return nil }

		data, err := os.ReadFile(path)
		if err != nil { return err }
		if !isGoMainPackage(data) { return nil }

		dir := filepath.Dir(rel)
		slashDir := filepath.ToSlash(dir)
		if slashDir == "." { return nil }

		candidatePath := filepath.ToSlash(filepath.Join(componentPath, dir, entry.Name()))
		if existingIdx, seen := seenDirs[slashDir]; seen {
			if entry.Name() == "main.go" {
				candidates[existingIdx].Evidence = []Evidence{{
					Kind: EvidenceConfig, Path: candidatePath,
					Detail: "A nested Go package contains a package-main entry point.", Strength: candidates[existingIdx].Confidence,
				}}
			}
			return nil
		}

		confidence := 0.90
		kind := "application"
		id := "go.package." + strings.ReplaceAll(slashDir, "/", ".")
		if strings.HasPrefix(slashDir, "examples/") {
			kind = "example"
			confidence = 0.84
			id = "go.example." + strings.ReplaceAll(strings.TrimPrefix(slashDir, "examples/"), "/", ".")
		} else if isGoAuxiliaryEntryPoint(slashDir) {
			kind = "tool"
			confidence = 0.80
			id = "go.tool." + strings.ReplaceAll(slashDir, "/", ".")
		}
		seenDirs[slashDir] = len(candidates)
		candidates = append(candidates, ExecutionCandidate{
			Kind: kind, ID: id, Command: "go run ./" + slashDir, Confidence: confidence,
			Evidence: []Evidence{{Kind: EvidenceConfig, Path: candidatePath, Detail: "A nested Go package contains a package-main entry point.", Strength: confidence}},
		})
		return nil
	})
	if err != nil { return nil, err }
	return candidates, nil
}

func isGoMainPackage(data []byte) bool {
	inBlockComment := false
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		for len(line) > 0 {
			if inBlockComment {
				if end := strings.Index(line, "*/"); end >= 0 {
					inBlockComment = false
					line = strings.TrimSpace(line[end+2:])
					continue
				}
				line = ""
				break
			}
			if strings.HasPrefix(line, "//") {
				line = ""
				break
			}
			if strings.HasPrefix(line, "/*") {
				if end := strings.Index(line[2:], "*/"); end >= 0 {
					line = strings.TrimSpace(line[2+end+2:])
					continue
				}
				inBlockComment = true
				line = ""
				break
			}
			break
		}
		if line == "" {
			continue
		}
		if line == "package main" || strings.HasPrefix(line, "package main ") || strings.HasPrefix(line, "package main\t") || strings.HasPrefix(line, "package main;") {
			return true
		}
		return false
	}
	return false
}

type PythonExecutionCandidateProvider struct{}
func (PythonExecutionCandidateProvider) Name() string { return "python" }
func (PythonExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Python" }
func (PythonExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	candidates := make([]ExecutionCandidate, 0, 8)

	runPrefix := ""
	switch component.PackageManager {
	case "uv":
		runPrefix = "uv run "
	case "poetry":
		runPrefix = "poetry run "
	case "pipenv":
		runPrefix = "pipenv run "
	case "pip":
		venvDir := ".venv"
		if _, err := os.Stat(filepath.Join(componentRoot, "venv")); err == nil {
			if _, errDot := os.Stat(filepath.Join(componentRoot, ".venv")); os.IsNotExist(errDot) {
				venvDir = "venv"
			}
		}
		if runtime.GOOS == "windows" {
			runPrefix = venvDir + `\Scripts\`
		} else {
			runPrefix = venvDir + "/bin/"
		}
	}

	// 1. Django: check for manage.py
	if _, err := os.Stat(filepath.Join(componentRoot, "manage.py")); err == nil {
		cmd := runPrefix + "python manage.py runserver"
		candidates = append(candidates, ExecutionCandidate{
			ID:         "python.django",
			Command:    cmd,
			Confidence: 0.98,
			Evidence: []Evidence{{
				Kind:     EvidenceConfig,
				Path:     filepath.ToSlash(filepath.Join(component.Path, "manage.py")),
				Detail:   "Django manage.py entry script exists.",
				Strength: 0.98,
			}},
		})
	}

	// 2. FastAPI: check for FastAPI application entry points
	if component.Framework == "FastAPI" || hasFastAPISignal(componentRoot) {
		fastapiEntries := []struct {
			relPath string
			module  string
		}{
			{"app/main.py", "app.main:app"},
			{"main.py", "main:app"},
			{"app.py", "app:app"},
			{"app/app.py", "app.app:app"},
			{"src/main.py", "src.main:app"},
			{"src/app/main.py", "src.app.main:app"},
		}
		for _, entry := range fastapiEntries {
			if _, err := os.Stat(filepath.Join(componentRoot, entry.relPath)); err == nil {
				uvicornCmd := runPrefix + "uvicorn " + entry.module
				if component.PackageManager == "pip" {
					uvicornCmd = runPrefix + "python -m uvicorn " + entry.module
				}
				candidates = append(candidates, ExecutionCandidate{
					ID:         "python.fastapi." + strings.ReplaceAll(filepath.Dir(entry.relPath), "/", "."),
					Command:    uvicornCmd,
					Confidence: 0.96,
					Evidence: []Evidence{{
						Kind:     EvidenceConfig,
						Path:     filepath.ToSlash(filepath.Join(component.Path, entry.relPath)),
						Detail:   "FastAPI application entry point found at " + entry.relPath + ".",
						Strength: 0.96,
					}},
				})
				break
			}
		}
	}

	// 3. Flask: check for Flask application entry points
	if component.Framework == "Flask" {
		flaskEntries := []string{"app.py", "wsgi.py", "main.py", "autoapp.py", "server.py", "run.py"}
		if component.Name != "" {
			flaskEntries = append(flaskEntries, component.Name+".py")
		}
		base := filepath.Base(componentRoot)
		if base != "" && base != "." && base != component.Name {
			flaskEntries = append(flaskEntries, base+".py")
		}
		hasFlaskEnv := false
		if envData, err := os.ReadFile(filepath.Join(componentRoot, ".flaskenv")); err == nil {
			hasFlaskEnv = true
			for _, line := range strings.Split(string(envData), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "FLASK_APP=") {
					appFile := strings.Trim(strings.TrimPrefix(line, "FLASK_APP="), "\"' ")
					if appFile != "" {
						flaskEntries = append([]string{appFile}, flaskEntries...)
					}
				}
			}
		}
		for _, file := range flaskEntries {
			if _, err := os.Stat(filepath.Join(componentRoot, file)); err == nil {
				flaskCmd := runPrefix + "flask run"
				if component.PackageManager == "pip" {
					flaskCmd = runPrefix + "python -m flask run"
				}
				if file != "app.py" && file != "wsgi.py" && !hasFlaskEnv {
					mod := strings.TrimSuffix(file, ".py")
					flaskCmd = runPrefix + "flask --app " + mod + " run"
					if component.PackageManager == "pip" {
						flaskCmd = runPrefix + "python -m flask --app " + mod + " run"
					}
				}
				candidates = append(candidates, ExecutionCandidate{
					ID:         "python.flask",
					Command:    flaskCmd,
					Confidence: 0.95,
					Evidence: []Evidence{{
						Kind:     EvidenceConfig,
						Path:     filepath.ToSlash(filepath.Join(component.Path, file)),
						Detail:   "Flask application entry point found at " + file + ".",
						Strength: 0.95,
					}},
				})
				break
			}
		}
	}

	// 4. Conventional Python entry files
	entryFiles := []struct {
		file       string
		confidence float64
	}{
		{"main.py", 0.90},
		{"app.py", 0.85},
		{"autoapp.py", 0.85},
		{"server.py", 0.85},
		{"run.py", 0.85},
		{"app/main.py", 0.88},
		{"app/app.py", 0.82},
		{"src/main.py", 0.85},
		{"src/app.py", 0.80},
		{"wsgi.py", 0.78},
	}
	if component.Name != "" {
		entryFiles = append(entryFiles, struct {
			file       string
			confidence float64
		}{component.Name + ".py", 0.85})
	}
	if base := filepath.Base(componentRoot); base != "" && base != "." && base != component.Name {
		entryFiles = append(entryFiles, struct {
			file       string
			confidence float64
		}{base + ".py", 0.85})
	}
	seenEntryFiles := make(map[string]bool)
	for _, entry := range entryFiles {
		if seenEntryFiles[entry.file] {
			continue
		}
		seenEntryFiles[entry.file] = true
		if _, err := os.Stat(filepath.Join(componentRoot, entry.file)); err != nil {
			continue
		}
		id := "python." + strings.ReplaceAll(strings.TrimSuffix(entry.file, ".py"), "/", ".")
		cmd := runPrefix + "python " + entry.file
		candidates = append(candidates, ExecutionCandidate{
			ID:         id,
			Command:    cmd,
			Confidence: entry.confidence,
			Evidence: []Evidence{{
				Kind:     EvidenceConfig,
				Path:     filepath.ToSlash(filepath.Join(component.Path, entry.file)),
				Detail:   "A conventional Python application entry file exists.",
				Strength: entry.confidence,
			}},
		})
	}

	// 5. Procfile entry point
	if procData, err := os.ReadFile(filepath.Join(componentRoot, "Procfile")); err == nil {
		for _, line := range strings.Split(string(procData), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "web:") {
				cmd := strings.TrimSpace(strings.TrimPrefix(trimmed, "web:"))
				if cmd != "" {
					candidates = append(candidates, ExecutionCandidate{
						ID:         "python.procfile",
						Command:    runPrefix + cmd,
						Confidence: 0.94,
						Evidence: []Evidence{{
							Kind:     EvidenceConfig,
							Path:     filepath.ToSlash(filepath.Join(component.Path, "Procfile")),
							Detail:   "A Procfile web command was found.",
							Strength: 0.94,
						}},
					})
				}
				break
			}
		}
	}

	// 6. Package modules exposing __main__.py
	entries, err := os.ReadDir(componentRoot)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || entry.Name() == "venv" || entry.Name() == "tests" {
				continue
			}
			if _, err := os.Stat(filepath.Join(componentRoot, entry.Name(), "__main__.py")); err == nil {
				candidates = append(candidates, ExecutionCandidate{
					ID:         "python.module." + entry.Name(),
					Command:    runPrefix + "python -m " + entry.Name(),
					Confidence: 0.94,
					Evidence: []Evidence{{
						Kind:     EvidenceConfig,
						Path:     filepath.ToSlash(filepath.Join(component.Path, entry.Name(), "__main__.py")),
						Detail:   "A Python package exposes an executable __main__.py module.",
						Strength: 0.94,
					}},
				})
			}
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Confidence != candidates[j].Confidence {
			return candidates[i].Confidence > candidates[j].Confidence
		}
		return candidates[i].ID < candidates[j].ID
	})
	return candidates, nil
}

func hasFastAPISignal(root string) bool {
	for _, f := range []string{"pyproject.toml", "requirements.txt", "Pipfile", "setup.py"} {
		if data, err := os.ReadFile(filepath.Join(root, f)); err == nil {
			if strings.Contains(strings.ToLower(string(data)), "fastapi") {
				return true
			}
		}
	}
	reqDir := filepath.Join(root, "requirements")
	if entries, err := os.ReadDir(reqDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".txt") {
				if data, err := os.ReadFile(filepath.Join(reqDir, e.Name())); err == nil {
					if strings.Contains(strings.ToLower(string(data)), "fastapi") {
						return true
					}
				}
			}
		}
	}
	return false
}

type NodeExecutionCandidateProvider struct{}
func (NodeExecutionCandidateProvider) Name() string { return "node" }
func (NodeExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Node" }
func (NodeExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	data, err := os.ReadFile(filepath.Join(componentRoot, "package.json"))
	if err != nil { return nil, nil }
	var pkg struct { Scripts map[string]string `json:"scripts"` }
	if err := json.Unmarshal(data, &pkg); err != nil { return nil, err }
	candidates := make([]ExecutionCandidate, 0, 2)
	for _, script := range []struct{ name string; confidence float64 }{{"start", 0.94}, {"dev", 0.82}} {
		if _, ok := pkg.Scripts[script.name]; !ok { continue }
		pm := component.PackageManager; if pm == "" { pm = "npm" }
		command := pm + " " + script.name
		if pm == "npm" && script.name != "start" && script.name != "test" {
			command = "npm run " + script.name
		}
		candidates = append(candidates, ExecutionCandidate{ID: "node.script."+script.name, Command: command, Confidence: script.confidence, Evidence: []Evidence{{Kind: EvidenceScript, Path: filepath.ToSlash(filepath.Join(component.Path, "package.json")), Detail: "package.json defines the "+script.name+" script.", Strength: script.confidence}}})
	}
	return candidates, nil
}

type JavaExecutionCandidateProvider struct{}
func (JavaExecutionCandidateProvider) Name() string { return "java" }
func (JavaExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Java" }
func (JavaExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	candidates := make([]ExecutionCandidate, 0, 2)
	if _, err := os.Stat(filepath.Join(componentRoot, "pom.xml")); err == nil {
		data, err := os.ReadFile(filepath.Join(componentRoot, "pom.xml")); if err != nil { return nil, err }
		if strings.Contains(string(data), "spring-boot-maven-plugin") {
			command := "mvn spring-boot:run"; if _, err := os.Stat(filepath.Join(componentRoot, "mvnw")); err == nil { command = "./mvnw spring-boot:run" }
			candidates = append(candidates, ExecutionCandidate{ID: "java.maven.spring-boot", Command: command, Confidence: 0.96, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, "pom.xml")), Detail: "Maven configuration declares the Spring Boot Maven plugin.", Strength: 0.96}}})
		}
	}
	for _, buildFile := range []string{"build.gradle", "build.gradle.kts"} {
		path := filepath.Join(componentRoot, buildFile); data, err := os.ReadFile(path)
		if err != nil { if os.IsNotExist(err) { continue }; return nil, err }
		text := string(data); command := "./gradlew run"; if _, err := os.Stat(filepath.Join(componentRoot, "gradlew")); err != nil { command = "gradle run" }
		if strings.Contains(text, "org.springframework.boot") {
			command = "gradle bootRun"; if _, err := os.Stat(filepath.Join(componentRoot, "gradlew")); err == nil { command = "./gradlew bootRun" }
			candidates = append(candidates, ExecutionCandidate{ID: "java.gradle.spring-boot", Command: command, Confidence: 0.96, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, buildFile)), Detail: "Gradle configuration declares the Spring Boot plugin.", Strength: 0.96}}}); continue
		}
		if strings.Contains(text, "application") {
			candidates = append(candidates, ExecutionCandidate{ID: "java.gradle.application", Command: command, Confidence: 0.90, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, buildFile)), Detail: "Gradle configuration declares the application plugin, which provides the run task.", Strength: 0.90}}})
		}
	}
	return candidates, nil
}

type RubyExecutionCandidateProvider struct{}
func (RubyExecutionCandidateProvider) Name() string { return "ruby" }
func (RubyExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Ruby" }
func (RubyExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	if _, err := os.Stat(filepath.Join(componentRoot, "Gemfile")); err != nil { if os.IsNotExist(err) { return nil, nil }; return nil, err }
	candidates := make([]ExecutionCandidate, 0, 2)
	if _, err := os.Stat(filepath.Join(componentRoot, "bin", "rails")); err == nil {
		candidates = append(candidates, ExecutionCandidate{ID: "ruby.rails", Command: "bin/rails server", Confidence: 0.96, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, "bin", "rails")), Detail: "The repository exposes the Rails executable under bin/rails.", Strength: 0.96}}})
	}
	for _, file := range []string{"main.rb", "app.rb"} {
		if _, err := os.Stat(filepath.Join(componentRoot, file)); err != nil { continue }
		candidates = append(candidates, ExecutionCandidate{ID: "ruby."+strings.TrimSuffix(file, ".rb"), Command: "bundle exec ruby "+file, Confidence: 0.88, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, file)), Detail: "A conventional Ruby application entry file exists.", Strength: 0.88}}})
	}
	return candidates, nil
}

type RustExecutionCandidateProvider struct{}
func (RustExecutionCandidateProvider) Name() string { return "rust" }
func (RustExecutionCandidateProvider) Supports(component Component) bool { return component.Language == "Rust" }
func (RustExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	componentRoot := root
	if component.Path != "" && component.Path != "." { componentRoot = filepath.Join(root, filepath.FromSlash(component.Path)) }
	candidates := make([]ExecutionCandidate, 0, 4)
	mainPath := filepath.Join(componentRoot, "src", "main.rs")
	if _, err := os.Stat(mainPath); err == nil {
		runCmd := "cargo run"
		if component.Path != "" && component.Path != "." {
			runCmd = "cargo run -p " + component.Name
		}
		candidates = append(candidates, ExecutionCandidate{ID: "rust.cargo-run", Command: runCmd, Confidence: 0.96, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, "src", "main.rs")), Detail: "Cargo project contains the conventional binary entry point at src/main.rs.", Strength: 0.96}}})
	}
	binDir := filepath.Join(componentRoot, "src", "bin")
	entries, err := os.ReadDir(binDir); if err != nil && !os.IsNotExist(err) { return nil, err }
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".rs" { continue }
		name := strings.TrimSuffix(entry.Name(), ".rs"); if name == "" { continue }
		binCmd := "cargo run --bin " + name
		if component.Path != "" && component.Path != "." {
			binCmd = "cargo run -p " + component.Name + " --bin " + name
		}
		candidates = append(candidates, ExecutionCandidate{ID: "rust.bin."+name, Command: binCmd, Confidence: 0.94, Evidence: []Evidence{{Kind: EvidenceConfig, Path: filepath.ToSlash(filepath.Join(component.Path, "src", "bin", entry.Name())), Detail: "Cargo project declares an executable binary under src/bin.", Strength: 0.94}}})
	}
	return candidates, nil
}


func primaryExecutionCandidates(candidates []ExecutionCandidate) []ExecutionCandidate {
	primary := make([]ExecutionCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Kind == "" || candidate.Kind == "application" {
			primary = append(primary, candidate)
		}
	}
	return primary
}

func isGoAuxiliaryEntryPoint(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case "docs", "scripts", "tools", "hack":
		return true
	default:
		return false
	}
}

type PHPExecutionCandidateProvider struct{}

func (PHPExecutionCandidateProvider) Name() string { return "php" }
func (PHPExecutionCandidateProvider) Supports(component Component) bool {
	return strings.EqualFold(component.Language, "php")
}

func (PHPExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	compDir := filepath.Join(root, filepath.FromSlash(component.Path))
	var candidates []ExecutionCandidate

	// Check artisan (Laravel)
	if _, err := os.Stat(filepath.Join(compDir, "artisan")); err == nil {
		candidates = append(candidates, ExecutionCandidate{
			ID:         "php.artisan.serve",
			Command:    "php artisan serve",
			Confidence: 0.95,
			Evidence: []Evidence{{
				Kind:     EvidenceManifest,
				Path:     filepath.Join(component.Path, "artisan"),
				Detail:   "Laravel artisan console found",
				Strength: 0.95,
			}},
		})
	}

	// Check composer.json scripts
	composerPath := filepath.Join(compDir, "composer.json")
	if data, err := os.ReadFile(composerPath); err == nil {
		var comp struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &comp) == nil {
			for _, scriptName := range []string{"dev", "start", "serve"} {
				if _, ok := comp.Scripts[scriptName]; ok {
					candidates = append(candidates, ExecutionCandidate{
						ID:         "php.composer." + scriptName,
						Command:    "composer run " + scriptName,
						Confidence: 0.90,
						Evidence: []Evidence{{
							Kind:     EvidenceManifest,
							Path:     filepath.Join(component.Path, "composer.json"),
							Detail:   fmt.Sprintf("composer script %q defined", scriptName),
							Strength: 0.90,
						}},
					})
				}
			}
		}
	}

	// Built-in PHP development server fallback
	candidates = append(candidates, ExecutionCandidate{
		ID:         "php.builtin.serve",
		Command:    "php -S 127.0.0.1:8000",
		Confidence: 0.70,
		Evidence: []Evidence{{
			Kind:     EvidenceSignalFile,
			Path:     component.Path,
			Detail:   "PHP built-in CLI server fallback",
			Strength: 0.70,
		}},
	})

	return candidates, nil
}

type ElixirExecutionCandidateProvider struct{}

func (ElixirExecutionCandidateProvider) Name() string { return "elixir" }
func (ElixirExecutionCandidateProvider) Supports(component Component) bool {
	return strings.EqualFold(component.Language, "elixir")
}

func (ElixirExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	compDir := filepath.Join(root, filepath.FromSlash(component.Path))
	var candidates []ExecutionCandidate

	mixPath := filepath.Join(compDir, "mix.exs")
	if data, err := os.ReadFile(mixPath); err == nil {
		content := string(data)
		if strings.Contains(content, ":phoenix") || strings.Contains(content, "phoenix") {
			candidates = append(candidates, ExecutionCandidate{
				ID:         "elixir.mix.phx.server",
				Command:    "mix phx.server",
				Confidence: 0.95,
				Evidence: []Evidence{{
					Kind:     EvidenceManifest,
					Path:     filepath.Join(component.Path, "mix.exs"),
					Detail:   "Phoenix framework dependency found in mix.exs",
					Strength: 0.95,
				}},
			})
		}
	}

	candidates = append(candidates, ExecutionCandidate{
		ID:         "elixir.mix.run",
		Command:    "mix run --no-halt",
		Confidence: 0.75,
		Evidence: []Evidence{{
			Kind:     EvidenceSignalFile,
			Path:     component.Path,
			Detail:   "Elixir mix standard runner",
			Strength: 0.75,
		}},
	})

	return candidates, nil
}

type DotnetExecutionCandidateProvider struct{}

func (DotnetExecutionCandidateProvider) Name() string { return "dotnet" }
func (DotnetExecutionCandidateProvider) Supports(component Component) bool {
	return strings.EqualFold(component.Language, "c#") || strings.EqualFold(component.Language, "dotnet")
}

func (DotnetExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	compDir := filepath.Join(root, filepath.FromSlash(component.Path))
	var candidates []ExecutionCandidate

	entries, _ := os.ReadDir(compDir)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".csproj") {
			candidates = append(candidates, ExecutionCandidate{
				ID:         "dotnet.run.project",
				Command:    "dotnet run --project " + entry.Name(),
				Confidence: 0.96,
				Evidence: []Evidence{{
					Kind:     EvidenceManifest,
					Path:     filepath.Join(component.Path, entry.Name()),
					Detail:   "C# project file found: " + entry.Name(),
					Strength: 0.96,
				}},
			})
			break
		}
	}

	candidates = append(candidates, ExecutionCandidate{
		ID:         "dotnet.run",
		Command:    "dotnet run",
		Confidence: 0.90,
		Evidence: []Evidence{{
			Kind:     EvidenceSignalFile,
			Path:     component.Path,
			Detail:   ".NET CLI standard runner",
			Strength: 0.90,
		}},
	})

	return candidates, nil
}

type SwiftExecutionCandidateProvider struct{}

func (SwiftExecutionCandidateProvider) Name() string { return "swift" }
func (SwiftExecutionCandidateProvider) Supports(component Component) bool {
	return strings.EqualFold(component.Language, "swift")
}

func (SwiftExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	var candidates []ExecutionCandidate
	candidates = append(candidates, ExecutionCandidate{
		ID:         "swift.run",
		Command:    "swift run",
		Confidence: 0.95,
		Evidence: []Evidence{{
			Kind:     EvidenceManifest,
			Path:     filepath.Join(component.Path, "Package.swift"),
			Detail:   "Swift Package Manager standard run command",
			Strength: 0.95,
		}},
	})
	return candidates, nil
}

type KotlinExecutionCandidateProvider struct{}

func (KotlinExecutionCandidateProvider) Name() string { return "kotlin" }
func (KotlinExecutionCandidateProvider) Supports(component Component) bool {
	return strings.EqualFold(component.Language, "kotlin")
}

func (KotlinExecutionCandidateProvider) Candidates(ctx context.Context, root string, component Component) ([]ExecutionCandidate, error) {
	compDir := filepath.Join(root, filepath.FromSlash(component.Path))
	var candidates []ExecutionCandidate

	gradleCmd := "gradle"
	if _, err := os.Stat(filepath.Join(compDir, "gradlew")); err == nil {
		gradleCmd = "./gradlew"
	}

	buildFile := filepath.Join(compDir, "build.gradle.kts")
	if data, err := os.ReadFile(buildFile); err == nil {
		content := string(data)
		if strings.Contains(content, "spring") || strings.Contains(content, "boot") {
			candidates = append(candidates, ExecutionCandidate{
				ID:         "kotlin.gradle.bootrun",
				Command:    gradleCmd + " bootRun",
				Confidence: 0.95,
				Evidence: []Evidence{{
					Kind:     EvidenceManifest,
					Path:     filepath.Join(component.Path, "build.gradle.kts"),
					Detail:   "Spring Boot plugin detected in build.gradle.kts",
					Strength: 0.95,
				}},
			})
		}
	}

	candidates = append(candidates, ExecutionCandidate{
		ID:         "kotlin.gradle.run",
		Command:    gradleCmd + " run",
		Confidence: 0.85,
		Evidence: []Evidence{{
			Kind:     EvidenceSignalFile,
			Path:     component.Path,
			Detail:   "Gradle application runner for Kotlin",
			Strength: 0.85,
		}},
	})

	return candidates, nil
}
