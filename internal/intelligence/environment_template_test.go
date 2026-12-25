package intelligence

import (
	"os"
	"strings"
	"testing"
)

func TestEnvironmentTemplateGeneration(t *testing.T) {
	model := ProjectModel{
		Name: "test-app",
		Port: 8080,
		Environment: EnvironmentModel{
			Variables: []EnvironmentVariable{
				{
					Name:     "DATABASE_URL",
					Required: true,
					Sources:  []string{"docker-compose.yml"},
				},
				{
					Name:     "PORT",
					Required: true,
					Sources:  []string{"server.js"},
				},
				{
					Name:     "OPTIONAL_FEATURE_FLAG",
					Required: false,
					Sources:  []string{"config.js"},
				},
			},
		},
	}

	tpl := GenerateEnvTemplate("/test", model)
	if !strings.Contains(tpl, "DATABASE_URL=postgresql://") {
		t.Fatalf("expected template to include DATABASE_URL with postgres placeholder: %s", tpl)
	}
	if !strings.Contains(tpl, "PORT=8080") {
		t.Fatalf("expected template to include PORT=8080: %s", tpl)
	}
	if !strings.Contains(tpl, "OPTIONAL_FEATURE_FLAG") {
		t.Fatalf("expected template to include OPTIONAL_FEATURE_FLAG: %s", tpl)
	}
}

func TestInspectEnvironmentStatus(t *testing.T) {
	tempDir := t.TempDir()
	model := ProjectModel{
		Name: "test-app",
		Environment: EnvironmentModel{
			Variables: []EnvironmentVariable{
				{
					Name:     "DEFINED_VAR",
					Required: true,
				},
				{
					Name:     "MISSING_REQ",
					Required: true,
				},
				{
					Name:     "MISSING_OPT",
					Required: false,
				},
			},
		},
	}

	// Write DEFINED_VAR to tempDir/.env
	envPath := tempDir + "/.env"
	if err := os.WriteFile(envPath, []byte("DEFINED_VAR=test_value\n"), 0644); err != nil {
		t.Fatal(err)
	}

	status := InspectEnvironmentStatus(tempDir, model)
	if len(status.Present) != 1 || status.Present[0] != "DEFINED_VAR" {
		t.Fatalf("expected DEFINED_VAR in present: %#v", status.Present)
	}
	if len(status.MissingRequired) != 1 || status.MissingRequired[0] != "MISSING_REQ" {
		t.Fatalf("expected MISSING_REQ in missing required: %#v", status.MissingRequired)
	}
	if len(status.MissingOptional) != 1 || status.MissingOptional[0] != "MISSING_OPT" {
		t.Fatalf("expected MISSING_OPT in missing optional: %#v", status.MissingOptional)
	}
}

func TestPlaceholderEnvDetection(t *testing.T) {
	cases := []struct {
		val  string
		want bool
	}{
		{"YOUR_DATABASE_URI", true},
		{"your_api_key_here", true},
		{"<paste-secret>", true},
		{"CHANGEME", true},
		{"REPLACE_ME", true},
		{"TODO", true},
		{"", false},
		{"mongodb://127.0.0.1:27017/expenses", false},
		{"postgresql://user:pass@localhost:5432/app", false},
		{"sk_live_9876543210", false},
	}
	for _, tc := range cases {
		if got := isPlaceholderEnvValue(tc.val); got != tc.want {
			t.Fatalf("isPlaceholderEnvValue(%q)=%v, want %v", tc.val, got, tc.want)
		}
	}

	root := t.TempDir()
	if err := os.MkdirAll(root+"/config", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/package.json", []byte(`{"name":"mern","scripts":{"start":"node server.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/server.js", []byte("console.log(process.env.MONGO_URI);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/config/config.env", []byte("MONGO_URI=YOUR_DATABASE_URI\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	model, err := Analyze(root)
	if err != nil {
		t.Fatal(err)
	}
	if model.Confidence > 0.75 {
		t.Fatalf("expected confidence capped at 0.75 with placeholder env, got %v", model.Confidence)
	}
	foundDiag := false
	for _, d := range model.Diagnostics {
		if strings.Contains(d, "MONGO_URI") && strings.Contains(d, "config/config.env") {
			foundDiag = true
		}
		if strings.Contains(d, "YOUR_DATABASE_URI") {
			t.Fatalf("diagnostic must not echo env value: %q", d)
		}
	}
	if !foundDiag {
		t.Fatalf("expected placeholder diagnostic for MONGO_URI, got %v", model.Diagnostics)
	}

	status := InspectEnvironmentStatus(root, model)
	if len(status.Placeholders) != 1 || status.Placeholders[0] != "MONGO_URI" {
		t.Fatalf("expected MONGO_URI in placeholders, got %#v", status.Placeholders)
	}
	if len(status.Present) != 0 {
		t.Fatalf("placeholder value should not be reported present: %#v", status.Present)
	}
}
