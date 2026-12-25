package intelligence

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EnvironmentStatus summarizes present and missing environment variables for a project.
type EnvironmentStatus struct {
	TotalVariables  int      `json:"total_variables"`
	Present         []string `json:"present"`
	MissingRequired []string `json:"missing_required"`
	MissingOptional []string `json:"missing_optional"`
	Placeholders    []string `json:"placeholders,omitempty"`
	Template        string   `json:"template,omitempty"`
}

// isPlaceholderEnvValue conservatively detects obvious unconfigured template values
// without exposing or rejecting real secrets.
func isPlaceholderEnvValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "<") && strings.HasSuffix(trimmed, ">") && len(trimmed) > 2 {
		return true
	}
	upper := strings.ToUpper(trimmed)
	switch upper {
	case "CHANGEME", "CHANGE_ME", "CHANGE-ME",
		"REPLACE_ME", "REPLACE-ME", "PLACEHOLDER",
		"TODO", "FIXME", "XXX", "TBD", "EXAMPLE":
		return true
	}
	for _, prefix := range []string{"YOUR_", "YOUR-", "INSERT_", "ENTER_", "PLACEHOLDER_", "REPLACE_WITH_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"_HERE", "-HERE", "_PLACEHOLDER"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}

// envFileSearchOrder returns env files from lowest to highest precedence.
func envFileSearchOrder() []string {
	return []string{"config/config.env", "config/.env", ".env", ".env.local"}
}

// detectPlaceholderEnvVars returns sorted key names and relative paths for any
// obvious placeholder assignments found in local env config files (never values).
func detectPlaceholderEnvVars(root string) []string {
	seen := make(map[string]string)
	for _, rel := range envFileSearchOrder() {
		vals, err := readEnvFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		for k, v := range vals {
			if isPlaceholderEnvValue(v) {
				seen[k] = rel
			} else if strings.TrimSpace(v) != "" {
				delete(seen, k)
			}
		}
	}
	for _, entry := range os.Environ() {
		name, value, ok := splitAssignment(entry)
		if ok && name != "" && strings.TrimSpace(value) != "" && !isPlaceholderEnvValue(value) {
			delete(seen, name)
		}
	}
	if len(seen) == 0 {
		return nil
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, fmt.Sprintf("placeholder value detected for %s in %s", k, seen[k]))
	}
	return out
}

// InspectEnvironmentStatus scans the repository to compare declared variables against
// active process and local file environment variables.
func InspectEnvironmentStatus(root string, model ProjectModel) EnvironmentStatus {
	// Read existing local files (lowest to highest precedence)
	existing := make(map[string]string)
	for _, f := range envFileSearchOrder() {
		vals, _ := readEnvFile(filepath.Join(root, filepath.FromSlash(f)))
		for k, v := range vals {
			existing[k] = v
		}
	}
	// Caller's process environment
	for _, entry := range os.Environ() {
		name, value, ok := splitAssignment(entry)
		if ok && name != "" && value != "" {
			existing[name] = value
		}
	}

	status := EnvironmentStatus{
		TotalVariables: len(model.Environment.Variables),
	}

	for _, v := range model.Environment.Variables {
		val, ok := existing[v.Name]
		if ok && isPlaceholderEnvValue(val) {
			status.Placeholders = append(status.Placeholders, v.Name)
			if v.Required {
				status.MissingRequired = append(status.MissingRequired, v.Name)
			} else {
				status.MissingOptional = append(status.MissingOptional, v.Name)
			}
			continue
		}
		if ok && strings.TrimSpace(val) != "" {
			status.Present = append(status.Present, v.Name)
		} else if v.Required {
			status.MissingRequired = append(status.MissingRequired, v.Name)
		} else {
			status.MissingOptional = append(status.MissingOptional, v.Name)
		}
	}

	sort.Strings(status.Present)
	sort.Strings(status.MissingRequired)
	sort.Strings(status.MissingOptional)
	sort.Strings(status.Placeholders)

	status.Template = GenerateEnvTemplate(root, model)
	return status
}

// GenerateEnvTemplate produces safe, placeholder-only .env template content.
// It never outputs secret values.
func GenerateEnvTemplate(root string, model ProjectModel) string {
	if len(model.Environment.Variables) == 0 {
		return "# No environment variables detected for this repository.\n"
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# Environment configuration template for %s\n", model.Name))
	sb.WriteString("# Generated automatically by Octo (zero secrets exposed)\n\n")

	// Split into required and optional
	var required []EnvironmentVariable
	var optional []EnvironmentVariable

	for _, v := range model.Environment.Variables {
		if v.Required {
			required = append(required, v)
		} else {
			optional = append(optional, v)
		}
	}

	if len(required) > 0 {
		sb.WriteString("### REQUIRED VARIABLES ###\n")
		for _, v := range required {
			src := ""
			if len(v.Sources) > 0 {
				src = fmt.Sprintf(" (required by: %s)", strings.Join(v.Sources, ", "))
			}
			sb.WriteString(fmt.Sprintf("#%s\n", src))
			sb.WriteString(fmt.Sprintf("%s=%s\n\n", v.Name, placeholderFor(v.Name, model)))
		}
	}

	if len(optional) > 0 {
		sb.WriteString("### OPTIONAL / DETECTED VARIABLES ###\n")
		for _, v := range optional {
			src := ""
			if len(v.Sources) > 0 {
				src = fmt.Sprintf(" (referenced in: %s)", strings.Join(v.Sources, ", "))
			}
			sb.WriteString(fmt.Sprintf("#%s\n", src))
			sb.WriteString(fmt.Sprintf("# %s=%s\n\n", v.Name, placeholderFor(v.Name, model)))
		}
	}

	return sb.String()
}

func placeholderFor(name string, model ProjectModel) string {
	upper := strings.ToUpper(name)
	switch {
	case upper == "PORT":
		if model.Port > 0 {
			return fmt.Sprintf("%d", model.Port)
		}
		return "3000"
	case strings.Contains(upper, "DATABASE_URL") || strings.Contains(upper, "DB_URL"):
		return "postgresql://postgres:postgres@localhost:5432/dbname"
	case strings.Contains(upper, "REDIS_URL"):
		return "redis://localhost:6379"
	case upper == "NODE_ENV" || upper == "ENVIRONMENT" || upper == "ENV" || upper == "APP_ENV":
		return "development"
	case upper == "DEBUG":
		return "true"
	case strings.Contains(upper, "HOST"):
		return "localhost"
	case strings.HasSuffix(upper, "_KEY") || strings.HasSuffix(upper, "_SECRET") || strings.HasSuffix(upper, "_TOKEN"):
		return "your_" + strings.ToLower(name) + "_here"
	default:
		return "your_" + strings.ToLower(name) + "_here"
	}
}
