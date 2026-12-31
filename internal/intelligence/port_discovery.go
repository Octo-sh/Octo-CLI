package intelligence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var portFlagPattern = regexp.MustCompile(`(?:^|\s)(?:--port|-p)(?:=|\s+)(\d{1,5})\b`)

var explicitPortPatterns = []*regexp.Regexp{
	portFlagPattern,
	regexp.MustCompile(`(?:^|\s)PORT=(\d{1,5})(?:\s|$)`),
	regexp.MustCompile(`-Dserver\.port=(\d{1,5})\b`),
	regexp.MustCompile(`(?:https?://|localhost:|127\.0\.0\.1:|0\.0\.0\.0:)(\d{4,5})\b`),
}

// discoverComponentPort returns a port only when repository evidence explicitly
// declares one. It deliberately does not infer ports from languages or frameworks.
// The third return value indicates that the declaration is strict: Octo must not
// silently rewrite it to another port.
func discoverComponentPort(root string, component Component, command string) (int, []Evidence, bool, error) {
	componentRoot := root
	if component.Path != "" && component.Path != "." {
		componentRoot = filepath.Join(root, filepath.FromSlash(component.Path))
	}

	if port, ok := extractExplicitPort(command); ok {
		return port, []Evidence{{
			Kind:     EvidenceScript,
			Path:     filepath.ToSlash(filepath.Join(component.Path, "run command")),
			Detail:   "Selected execution command explicitly declares TCP port " + strconv.Itoa(port) + ".",
			Strength: 0.98,
		}}, true, nil
	}

	if component.Language == "Node" {
		if port, evidence, strict, err := discoverNodeScriptPort(componentRoot, component.Path, command); err != nil {
			return 0, nil, false, err
		} else if port > 0 {
			return port, evidence, strict, nil
		}
	}

	if component.Language == "Java" {
		if port, evidence, err := discoverJavaApplicationPort(componentRoot, component.Path); err != nil {
			return 0, nil, false, err
		} else if port > 0 {
			return port, evidence, true, nil
		}
	}

	if component.Language == "Go" {
		if port, evidence, err := discoverGoSourcePort(componentRoot, component.Path); err != nil {
			return 0, nil, false, err
		} else if port > 0 {
			return port, evidence, true, nil
		}
	}

	if port, evidence, err := discoverComposePort(root, component); err != nil {
		return 0, nil, false, err
	} else if port > 0 {
		return port, evidence, false, nil
	}

	if port, evidence, err := discoverDockerfilePort(componentRoot, component.Path); err != nil {
		return 0, nil, false, err
	} else if port > 0 {
		return port, evidence, false, nil
	}

	if port, evidence, err := discoverEnvFilePort(componentRoot, component.Path); err != nil {
		return 0, nil, false, err
	} else if port > 0 {
		return port, evidence, false, nil
	}

	return 0, nil, false, nil
}

func extractExplicitPort(value string) (int, bool) {
	for _, pattern := range explicitPortPatterns {
		matches := pattern.FindStringSubmatch(value)
		if len(matches) < 2 {
			continue
		}
		port, err := strconv.Atoi(matches[1])
		if err == nil && port > 0 && port < 65536 {
			return port, true
		}
	}
	return 0, false
}

// ExtractPortFromText parses a port number from runtime logs, verification messages, or error strings.
func ExtractPortFromText(text string) int {
	if text == "" {
		return 0
	}
	patterns := []*regexp.Regexp{
		portFlagPattern,
		regexp.MustCompile(`(?i)(?:^|[^\w-])port\s+(\d{2,5})\b`),
		regexp.MustCompile(`(?:127\.0\.0\.1|0\.0\.0\.0|localhost|:):(\d{2,5})\b`),
		regexp.MustCompile(`:(\d{2,5}):\s+bind:\s+address already in use`),
		regexp.MustCompile(`listen\s+tcp\s+:?(\d{2,5})`),
	}
	for _, p := range patterns {
		matches := p.FindStringSubmatch(text)
		if len(matches) >= 2 {
			if port, err := strconv.Atoi(matches[1]); err == nil && port > 0 && port < 65536 {
				return port
			}
		}
	}
	return 0
}

func discoverNodeScriptPort(root, componentPath, command string) (int, []Evidence, bool, error) {
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil, false, nil
		}
		return 0, nil, false, err
	}

	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return 0, nil, false, err
	}

	fields := strings.Fields(command)
	if len(fields) == 0 {
		return 0, nil, false, nil
	}
	script := fields[len(fields)-1]
	run, ok := pkg.Scripts[script]
	if !ok {
		return 0, nil, false, nil
	}
	if port, ok := extractExplicitPort(run); ok {
		return port, []Evidence{{
			Kind:     EvidenceScript,
			Path:     filepath.ToSlash(filepath.Join(componentPath, "package.json")),
			Detail:   "The selected package script explicitly declares TCP port " + strconv.Itoa(port) + ".",
			Strength: 0.97,
		}}, true, nil
	}
	// Create React App (react-scripts start) binds to PORT and defaults to 3000.
	// Keep it non-strict so Octo shifts automatically when 3000 is occupied.
	if strings.Contains(run, "react-scripts") && strings.Contains(run, "start") {
		return 3000, []Evidence{{
			Kind:     EvidenceScript,
			Path:     filepath.ToSlash(filepath.Join(componentPath, "package.json")),
			Detail:   "react-scripts start honors PORT and defaults to TCP port 3000 (non-strict, shifts if busy).",
			Strength: 0.92,
		}}, false, nil
	}
	return 0, nil, false, nil
}

func discoverJavaApplicationPort(root, componentPath string) (int, []Evidence, error) {
	paths := []string{
		filepath.Join(root, "src", "main", "resources", "application.properties"),
		filepath.Join(root, "application.properties"),
	}
	pattern := regexp.MustCompile(`(?m)^\s*server\.port\s*=\s*(\d+)\s*$`)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return 0, nil, err
		}
		matches := pattern.FindStringSubmatch(string(data))
		if len(matches) < 2 {
			continue
		}
		port, err := strconv.Atoi(matches[1])
		if err != nil || port <= 0 || port >= 65536 {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(componentPath, strings.TrimPrefix(path, root+string(filepath.Separator))))
		return port, []Evidence{{
			Kind:     EvidenceConfig,
			Path:     rel,
			Detail:   "Spring application configuration explicitly declares server.port " + strconv.Itoa(port) + ".",
			Strength: 0.98,
		}}, nil
	}
	return 0, nil, nil
}

func discoverComposePort(root string, component Component) (int, []Evidence, error) {
	path := findComposeFile(root)
	if path == "" {
		return 0, nil, nil
	}
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		return 0, nil, nil
	}
	var compose composeFile
	if err := yaml.Unmarshal(data, &compose); err != nil {
		return 0, nil, nil
	}
	for name, service := range compose.Services {
		isMatch := name == component.Name || name == "app" || name == "web"
		if !isMatch && service.Build != nil {
			buildCtx := composeBuild(service.Build)
			if buildCtx == "." || buildCtx == component.Path {
				isMatch = true
			}
		}
		if !isMatch {
			continue
		}
		ports := composePorts(service.Ports)
		for _, portMapping := range ports {
			parts := strings.Split(portMapping, ":")
			var hostPortStr string
			if len(parts) >= 2 {
				hostPortStr = parts[0]
			} else {
				hostPortStr = parts[0]
			}
			if hostPort, err := strconv.Atoi(hostPortStr); err == nil && hostPort > 0 && hostPort < 65536 {
				return hostPort, []Evidence{{
					Kind:     EvidenceConfig,
					Path:     filepath.ToSlash(path),
					Detail:   "Docker Compose service " + name + " declares port " + strconv.Itoa(hostPort) + ".",
					Strength: 0.95,
				}}, nil
			}
		}
	}
	return 0, nil, nil
}

func discoverDockerfilePort(root, componentPath string) (int, []Evidence, error) {
	data, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil, nil
		}
		return 0, nil, err
	}
	pattern := regexp.MustCompile(`(?m)^\s*EXPOSE\s+(\d{1,5})\b`)
	matches := pattern.FindStringSubmatch(string(data))
	if len(matches) < 2 {
		return 0, nil, nil
	}
	port, err := strconv.Atoi(matches[1])
	if err != nil || port <= 0 || port >= 65536 {
		return 0, nil, nil
	}
	return port, []Evidence{{
		Kind:     EvidenceConfig,
		Path:     filepath.ToSlash(filepath.Join(componentPath, "Dockerfile")),
		Detail:   "Dockerfile explicitly exposes container port " + strconv.Itoa(port) + ".",
		Strength: 0.90,
	}}, nil
}

func discoverEnvFilePort(root, componentPath string) (int, []Evidence, error) {
	for _, file := range []string{".env", ".env.local", ".env.example", "config/config.env", "config/.env"} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			continue
		}
		pattern := regexp.MustCompile(`(?m)^\s*(?:PORT|SERVER_PORT)\s*=\s*"?(\d{1,5})"?\s*$`)
		matches := pattern.FindStringSubmatch(string(data))
		if len(matches) >= 2 {
			port, err := strconv.Atoi(matches[1])
			if err == nil && port > 0 && port < 65536 {
				return port, []Evidence{{
					Kind:     EvidenceConfig,
					Path:     filepath.ToSlash(filepath.Join(componentPath, file)),
					Detail:   "Environment configuration explicitly declares PORT " + strconv.Itoa(port) + ".",
					Strength: 0.90,
				}}, nil
			}
		}
	}
	return 0, nil, nil
}

var goPortPatterns = []*regexp.Regexp{
	regexp.MustCompile(`ListenAndServe\(\s*"([^"\n:]*:)?(\d{1,5})"`),
	regexp.MustCompile(`\b[a-zA-Z0-9_]+\.Run\(\s*"([^"\n:]*:)?(\d{1,5})"`),
	regexp.MustCompile(`\b[a-zA-Z0-9_]+\.Start\(\s*"([^"\n:]*:)?(\d{1,5})"`),
}

var goPackageMainPattern = regexp.MustCompile(`(?m)^\s*package\s+main\b`)

func discoverGoSourcePort(root, componentPath string) (int, []Evidence, error) {
	var discoveredPort int
	var discoveredEvidence []Evidence

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != root && (ignoredExecutionDir(d.Name()) || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}

		if !goPackageMainPattern.Match(data) {
			return nil
		}

		content := string(data)
		for _, pattern := range goPortPatterns {
			matches := pattern.FindStringSubmatch(content)
			if len(matches) >= 3 {
				port, err := strconv.Atoi(matches[2])
				if err == nil && port > 0 && port < 65536 {
					rel, relErr := filepath.Rel(root, path)
					if relErr != nil {
						rel = d.Name()
					}
					evidencePath := filepath.ToSlash(filepath.Join(componentPath, rel))
					discoveredPort = port
					discoveredEvidence = []Evidence{{
						Kind:     EvidenceScript,
						Path:     evidencePath,
						Detail:   "Go main package source declares TCP port " + strconv.Itoa(port) + ".",
						Strength: 0.95,
					}}
					return filepath.SkipAll
				}
			}
		}
		return nil
	})

	if err != nil {
		return 0, nil, err
	}
	return discoveredPort, discoveredEvidence, nil
}
