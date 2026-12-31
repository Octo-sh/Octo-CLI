package intelligence

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverComponentPortFromCommand(t *testing.T) {
	component := Component{Name: "web", Path: ".", Language: "Node"}
	port, evidence, strict, err := discoverComponentPort("/tmp/project", component, "npm run dev -- --port 4173")
	if err != nil {
		t.Fatal(err)
	}
	if port != 4173 {
		t.Fatalf("port=%d, want 4173", port)
	}
	if !strict {
		t.Fatal("expected explicit command port to be strict")
	}
	if len(evidence) != 1 || evidence[0].Kind != EvidenceScript {
		t.Fatalf("unexpected evidence: %#v", evidence)
	}
}

func TestAnalyzeNodeScriptPort(t *testing.T) {
	root := t.TempDir()
	writeFile := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("package.json", `{"name":"web","scripts":{"start":"vite --host 0.0.0.0 --port 4173"},"dependencies":{"vite":"7.0.0"}}`)

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Port != 4173 {
		t.Fatalf("port=%d, want 4173", model.Port)
	}
	if len(model.Components) != 1 || model.Components[0].Port != 4173 || !model.Components[0].PortStrict {
		t.Fatalf("component port=%d, want 4173", model.Components[0].Port)
	}
}

func TestAnalyzeJavaApplicationPort(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "main", "resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pom.xml"), []byte(`<project><build><plugins><plugin><artifactId>spring-boot-maven-plugin</artifactId></plugin></plugins></build></project>`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "src", "main", "resources", "application.properties"), []byte("server.port=8081\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Port != 8081 {
		t.Fatalf("port=%d, want 8081", model.Port)
	}
}

func TestAnalyzeDoesNotInferPortFromLanguage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Port != 0 {
		t.Fatalf("port=%d, want 0", model.Port)
	}
}

func TestAnalyzeStrictPortFromNodeScript(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte("{\"name\":\"web\",\"scripts\":{\"start\":\"vite --port 4173\"}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if !model.Components[0].PortStrict {
		t.Fatal("expected Node script port to be strict")
	}
}

func TestDiscoverGoSourcePort(t *testing.T) {
	// Case 1: ListenAndServe(":8080")
	t.Run("ListenAndServe", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/srv\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package main

import "net/http"

func main() {
	http.ListenAndServe(":8080", nil)
}
`
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}

		model, err := Analyze(root)
		if err != nil {
			t.Fatal(err)
		}
		if model.Port != 8080 {
			t.Fatalf("port=%d, want 8080", model.Port)
		}
		if len(model.Components) != 1 || model.Components[0].Port != 8080 || !model.Components[0].PortStrict {
			t.Fatalf("component port=%d, strict=%v", model.Components[0].Port, model.Components[0].PortStrict)
		}
	})

	// Case 2: r.Run(":9000")
	t.Run("RouterRun", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/ginapp\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package main

type Router struct{}
func (r *Router) Run(addr string) error { return nil }

func main() {
	r := &Router{}
	r.Run(":9000")
}
`
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}

		model, err := Analyze(root)
		if err != nil {
			t.Fatal(err)
		}
		if model.Port != 9000 {
			t.Fatalf("port=%d, want 9000", model.Port)
		}
	})

	// Case 3: No literal (port 0)
	t.Run("NoLiteral", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		src := `package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	http.ListenAndServe(fmt.Sprintf(":%s", port), nil)
}
`
		if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}

		model, err := Analyze(root)
		if err != nil {
			t.Fatal(err)
		}
		if model.Port != 0 {
			t.Fatalf("port=%d, want 0", model.Port)
		}
	})
}

func TestAnalyzeConfigEnvPortIsNonStrict(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"api","scripts":{"start":"node server.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "config.env"), []byte("PORT=5000\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Port != 5000 {
		t.Fatalf("port=%d, want 5000", model.Port)
	}
	if len(model.Components) != 1 || model.Components[0].Port != 5000 || model.Components[0].PortStrict {
		t.Fatalf("component=%+v, want port=5000 strict=false", model.Components[0])
	}
}

func TestAnalyzeReactScriptsPortIsNonStrictAndShiftsWhenBusy(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"name":"web","scripts":{"start":"react-scripts start"},"dependencies":{"react":"18.2.0","react-scripts":"5.0.1"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Port != 3000 {
		t.Fatalf("port=%d, want 3000", model.Port)
	}
	if len(model.Components) != 1 || model.Components[0].Port != 3000 || model.Components[0].PortStrict {
		t.Fatalf("component=%+v, want port=3000 strict=false", model.Components[0])
	}

	// Simulate busy port 3000 by reserving it.
	assignments, err := AllocateComponentPortsWithServices(model.Components, []Service{{Name: "other", Ports: []string{"3000:3000"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(assignments) != 1 || assignments[0].Resolved == 3000 || !assignments[0].Automatic {
		t.Fatalf("expected automatic shift off busy port 3000, got %+v", assignments)
	}
}

func TestNodeScriptPortFlags(t *testing.T) {
	for _, tc := range []struct {
		script string
		want   int
	}{
		{"vite --host 0.0.0.0 --port 5174", 5174},
		{"astro dev -p 4322", 4322},
		{"remix dev --port=8002", 8002},
		{"vite preview -p=4174", 4174},
		{"astro dev --port 65536", 0},
		{"remix dev --debug-port 9229", 0},
		{"vite --port 123456", 0},
		{"vite --port 0", 0},
	} {
		t.Run(tc.script, func(t *testing.T) {
			root := t.TempDir()
			manifest := `{"scripts":{"dev":"` + tc.script + `","other":"vite --port 9999"}}`
			if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := ExtractPortFromText(tc.script); got != tc.want {
				t.Errorf("text port = %d, want %d", got, tc.want)
			}
			port, evidence, strict, err := discoverNodeScriptPort(root, "web", "npm run dev")
			if err != nil {
				t.Fatal(err)
			}
			if port != tc.want || strict != (tc.want != 0) {
				t.Fatalf("script port = %d, strict = %t, want port %d", port, strict, tc.want)
			}
			if tc.want == 0 {
				if len(evidence) != 0 {
					t.Errorf("unexpected evidence: %#v", evidence)
				}
			} else if len(evidence) != 1 || evidence[0].Kind != EvidenceScript || evidence[0].Path != "web/package.json" {
				t.Errorf("unexpected script evidence: %#v", evidence)
			}
		})
	}
}
