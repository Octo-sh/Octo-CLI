package intelligence

import (
  "context"
  "encoding/json"
  "os"
  "path/filepath"
  "strings"
    "github.com/Octo-sh/Octo-CLI/v2/internal/secrets"
  "sort"
)

func Analyze(path string) (ProjectModel, error) {
  info, err := detectProject(path)
  if err != nil { return ProjectModel{}, err }
  root, err := filepath.Abs(path)
  if err != nil { return ProjectModel{}, err }

  runtimeVersion := info.RuntimeVersion
  if runtimeVersion == "" && info.Language != "Node" {
    runtimeVersion = info.Version
  }

  m := ProjectModel{Name: info.Name, Root: root, Language: info.Language, RuntimeVersion: runtimeVersion,
    rustVersionIsMinimum: info.rustVersionIsMinimum,
    PackageManager: info.PackageManager, RunCommand: info.RunCommand, SetupCommand: info.SetupCommand,
    Monorepo: info.IsMonorepo, Port: info.Port, Confidence: 0.20}

  if f := signalFile(root, info.Language); f != "" {
    m.Evidence = append(m.Evidence, Evidence{Kind: EvidenceSignalFile, Path:f, Detail:"Primary language signal.", Strength:0.85})
  }
  if f := lockfile(root, info.PackageManager); f != "" {
    m.Evidence = append(m.Evidence, Evidence{Kind: EvidenceLockfile, Path:f, Detail:"Lockfile supports the detected package manager.", Strength:0.95})
  }
   if f := monorepoMarker(root); f != "" {
    m.Evidence = append(m.Evidence, Evidence{Kind: EvidenceConfig, Path:f, Detail:"Workspace configuration indicates a monorepo.", Strength:0.95})
  }
  m.Framework = detectFramework(root, info.Language)
  if m.Framework != "" {
    m.Evidence = append(m.Evidence, Evidence{Kind:EvidenceManifest, Path:frameworkPath(root, info.Language),
      Detail:"Detected framework: "+m.Framework, Strength:0.90})
  }
  m.Confidence = confidence(m.Evidence, false)
  services, composeEvidence, composeFound, err := discoverComposeServices(root)
  if err != nil { return ProjectModel{}, err }
  if composeFound {
    m.Services = services
    m.Evidence = append(m.Evidence, composeEvidence...)
  }

  components, workspaceEvidence, diagnostics, isMonorepo, err := discoverAllComponents(root, info, m.Services)
  if err != nil { return ProjectModel{}, err }
  m.Evidence = append(m.Evidence, workspaceEvidence...)
  m.Diagnostics = diagnostics
  m.Components = components
  m.Monorepo = isMonorepo

  if composeFound {
    linkComponentComposeServices(m.Components, m.Services)
  }

  if m.Language == "Unknown" || m.Language == "" {
    if len(m.Components) > 0 {
      firstLang := m.Components[0].Language
      allSame := true
      for _, c := range m.Components {
        if c.Language != firstLang {
          allSame = false
          break
        }
      }
      if allSame && firstLang != "" && firstLang != "Unknown" {
        m.Language = firstLang
      } else {
        m.Language = "Mixed"
      }
    }
  }

  envVars, err := discoverEnvironment(root, info.Language)
  if err != nil { return ProjectModel{}, err }
  m.Environment = envVars
  placeholderWarnings := detectPlaceholderEnvVars(root)
  if len(placeholderWarnings) > 0 {
    m.Diagnostics = append(m.Diagnostics, placeholderWarnings...)
  }

  if err := discoverComponentNetworkReferences(root, m.Components, m.Services); err != nil {
    return ProjectModel{}, err
  }
  m.Environment.Resolutions = ResolveEnvironmentBindings(m)

  providers := NewExecutionCandidateProviders()
	decisionProvider := OptionalDecisionProvider()
  for i := range m.Components {
    candidates, err := providers.Candidates(context.Background(), root, m.Components[i])
    if err != nil {
      return ProjectModel{}, err
    }
    m.Components[i].ExecutionCandidates = candidates
    primary := primaryExecutionCandidates(candidates)
    if len(primary) == 0 {
      m.Components[i].Role = "library"
      m.Components[i].NonRunnableReason = "workspace library without executable entry point"
      m.Components[i].RunCommand = ""
      m.Components[i].IsAuxiliary = IsAuxiliaryComponent(m.Components[i])
      continue
    }
    m.Components[i].Role = "application"
    m.Components[i].IsAuxiliary = IsAuxiliaryComponent(m.Components[i])
    selected, err := SelectExecutionCandidateWithProvider(context.Background(), candidates, decisionProvider)
    if err != nil {
      return ProjectModel{}, err
    }
    m.Components[i].RunCommand = selected.Command
    m.Components[i].Confidence = selected.Confidence

    port, portEvidence, portStrict, err := discoverComponentPort(root, m.Components[i], selected.Command)
    if err != nil {
      return ProjectModel{}, err
    }
    if port > 0 {
      m.Components[i].Port = port
      m.Components[i].PortStrict = portStrict
      m.Components[i].Evidence = append(m.Components[i].Evidence, portEvidence...)
      if m.Components[i].Path == "." && i == 0 {
        m.Port = port
        m.Evidence = append(m.Evidence, portEvidence...)
      }
    }

    if m.Components[i].Path == "." && i == 0 {
      m.RunCommand = selected.Command
      m.Confidence = confidence(m.Evidence, true)
    }
  }

  if m.RunCommand == "" && len(m.Components) == 1 && m.Components[0].RunCommand != "" {
    m.RunCommand = m.Components[0].RunCommand
  }
  if len(placeholderWarnings) > 0 && m.Confidence > 0.75 {
    m.Confidence = 0.75
  }

  override, overridePath, err := LoadRepositoryOverride(root)
  if err == nil && override != nil {
    ApplyRepositoryOverrides(&m, override, overridePath)
    if len(m.Components) > 0 && m.Components[0].Path == "." && m.Components[0].RunCommand != "" {
      m.RunCommand = m.Components[0].RunCommand
      if m.Components[0].Port > 0 {
        m.Port = m.Components[0].Port
      }
    }
    relPath, _ := filepath.Rel(root, overridePath)
    if relPath == "" { relPath = filepath.Base(overridePath) }
    m.Evidence = append(m.Evidence, Evidence{
      Kind:     EvidenceConfig,
      Path:     relPath,
      Detail:   "Repository-level strategy override (.octo.yaml) applied",
      Strength: 1.0,
    })
  }
  return m, nil
}

func signalFile(root, lang string) string {
  if lang == "Go" {
    if _, e := os.Stat(filepath.Join(root, "go.mod")); e == nil {
      return "go.mod"
    }
    if _, e := os.Stat(filepath.Join(root, "go.work")); e == nil {
      return "go.work"
    }
    return ""
  }
  files:=map[string]string{"Node":"package.json","Java":"pom.xml","Python":"pyproject.toml","Go":"go.mod","Rust":"Cargo.toml","Ruby":"Gemfile","PHP":"composer.json","Elixir":"mix.exs"}
  f:=files[lang]
  if f != "" {
    if _, e := os.Stat(filepath.Join(root, f)); e == nil {
      return f
    }
  }
  if eco, ok := DefaultEcosystemRegistry().FindEcosystem(lang); ok {
    for _, f := range eco.Files {
      if _, e := os.Stat(filepath.Join(root, f)); e == nil {
        return f
      }
    }
    for _, pat := range eco.FilePatterns {
      entries, err := os.ReadDir(root)
      if err == nil {
        for _, entry := range entries {
          if !entry.IsDir() {
            if matched, _ := filepath.Match(pat, entry.Name()); matched {
              return entry.Name()
            }
          }
        }
      }
    }
  }
  return ""
}
func lockfile(root, pm string) string {
  files:=map[string]string{
    "pnpm":"pnpm-lock.yaml",
    "yarn":"yarn.lock",
    "bun":"bun.lock",
    "npm":"package-lock.json",
    "cargo":"Cargo.lock",
    "poetry":"poetry.lock",
    "uv":"uv.lock",
    "composer":"composer.lock",
    "mix":"mix.lock",
  }
  f:=files[pm]
  if f != "" {
    if _, e := os.Stat(filepath.Join(root, f)); e == nil {
      return f
    }
  }
  for _, eco := range DefaultEcosystemRegistry().Ecosystems() {
    for _, h := range eco.PackageManagers {
      if strings.EqualFold(h.Manager, pm) {
        target := h.File
        if h.Lockfile != "" {
          target = h.Lockfile
        }
        if _, e := os.Stat(filepath.Join(root, target)); e == nil {
          return target
        }
      }
    }
  }
  return ""
}
func monorepoMarker(root string) string {
  for _,f:=range []string{"pnpm-workspace.yaml","nx.json","turbo.json","lerna.json","rush.json","go.work"} {
    if _,e:=os.Stat(filepath.Join(root,f));e==nil{return f}
  }
  if cargoData, err := os.ReadFile(filepath.Join(root, "Cargo.toml")); err == nil {
    if strings.Contains(string(cargoData), "[workspace]") {
      return "Cargo.toml"
    }
  }
  return ""
}
func detectFramework(root, lang string) string {
  if lang=="Node" {
    data,e:=os.ReadFile(filepath.Join(root,"package.json")); if e!=nil{return ""}
    var p struct{Dependencies map[string]string `json:"dependencies"`; DevDependencies map[string]string `json:"devDependencies"`}
    if json.Unmarshal(data,&p)!=nil{return ""}
    deps:=map[string]bool{};for k:=range p.Dependencies{deps[k]=true};for k:=range p.DevDependencies{deps[k]=true}
    for _,f:=range []struct{name,dep string}{{"Next.js","next"},{"React","react"},{"Vue","vue"},{"Nuxt","nuxt"},{"Svelte","svelte"},{"Express","express"},{"Fastify","fastify"},{"NestJS","@nestjs/core"}}{
      if deps[f.dep]{return f.name}
    }
  }
  if lang=="Python" {
    if _, e := os.Stat(filepath.Join(root, ".flaskenv")); e == nil {
      return "Flask"
    }
    candidates := []string{"requirements.txt", "pyproject.toml", "Pipfile", "setup.py", "setup.cfg"}
    reqDir := filepath.Join(root, "requirements")
    if entries, err := os.ReadDir(reqDir); err == nil {
      for _, e := range entries {
        if !e.IsDir() && strings.HasSuffix(e.Name(), ".txt") {
          candidates = append(candidates, filepath.Join("requirements", e.Name()))
        }
      }
    }
    for _, f := range candidates {
      data, e := os.ReadFile(filepath.Join(root, f)); if e != nil { continue }
      s := strings.ToLower(string(data))
      if strings.Contains(s, "fastapi") { return "FastAPI" }
      if strings.Contains(s, "django") { return "Django" }
      if strings.Contains(s, "flask") { return "Flask" }
    }
  }

  // Check declarative ecosystem registry for registered frameworks
  if lang == "Node" {
    // Node package.json dependencies were already checked with exact keys above;
    // avoid substring fallbacks matching unrelated names like "i18next" -> "next".
    return ""
  }
  if eco, ok := DefaultEcosystemRegistry().FindEcosystem(lang); ok {
    for _, fw := range eco.Frameworks {
      for _, ind := range fw.Indicators {
        if _, err := os.Stat(filepath.Join(root, ind)); err == nil {
          return fw.Name
        }
      }
      manifests := fw.ManifestFiles
      if len(manifests) == 0 {
        manifests = eco.Files
      }
      for _, mf := range manifests {
        data, err := os.ReadFile(filepath.Join(root, mf))
        if err != nil {
          continue
        }
        content := strings.ToLower(string(data))
        for _, pat := range fw.DependencyPatterns {
          if strings.Contains(content, strings.ToLower(pat)) {
            return fw.Name
          }
        }
      }
    }
  }
  return ""
}
func frameworkPath(root, lang string) string {
  if lang == "Node" { return "package.json" }
  for _, f := range []string{".flaskenv", "requirements.txt", "pyproject.toml", "Pipfile", "setup.py"} {
    if _, e := os.Stat(filepath.Join(root, f)); e == nil {
      return f
    }
  }
  return "pyproject.toml"
}
func confidence(ev []Evidence, hasRun bool) float64 {
  if len(ev)==0{return 0.20};var sum float64;for _,e:=range ev{sum+=e.Strength};c:=sum/float64(len(ev));if hasRun{c+=0.10};if c>0.99{c=0.99};return c
}


func discoverEnvironment(root, language string) (EnvironmentModel, error) {
	vars, err := secrets.ScanForEnvVars(root, language)
	if err != nil {
		return EnvironmentModel{}, err
	}

	byName := make(map[string]EnvironmentVariable)
	for _, v := range vars {
		item := byName[v.Name]
		item.Name = v.Name
		item.Required = item.Required || v.Required
		if v.File != "" {
			rel, err := filepath.Rel(root, v.File)
			if err == nil {
				rel = filepath.ToSlash(rel)
				item.Sources = append(item.Sources, rel)
			}
		}
		byName[v.Name] = item
	}

	out := EnvironmentModel{Variables: make([]EnvironmentVariable, 0, len(byName))}
	for _, item := range byName {
		sort.Strings(item.Sources)
		out.Variables = append(out.Variables, item)
	}
	sort.Slice(out.Variables, func(i, j int) bool { return out.Variables[i].Name < out.Variables[j].Name })
	return out, nil
}

func linkComponentComposeServices(components []Component, services []Service) {
	for i := range components {
		compPath := filepath.Clean(components[i].Path)
		for _, svc := range services {
			if svc.Build == "" {
				continue
			}
			buildPath := filepath.Clean(svc.Build)
			if buildPath == compPath || (compPath == "." && (buildPath == "." || buildPath == "")) {
				for _, dep := range svc.DependsOn {
					found := false
					for _, d := range components[i].DependsOn {
						if d == dep {
							found = true
							break
						}
					}
					if !found {
						components[i].DependsOn = append(components[i].DependsOn, dep)
					}
				}
			}
		}
	}
}
