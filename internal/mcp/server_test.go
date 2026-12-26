package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Octo-sh/Octo-CLI/v2/internal/intelligence"
)

func TestServerInitialize(t *testing.T) {
	s := NewServer()

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0"}}}` + "\n"
	in := strings.NewReader(req)
	var out bytes.Buffer

	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}

	data, _ := json.Marshal(resp.Result)
	var result InitializeResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}

	if result.ProtocolVersion != ProtocolVersion {
		t.Fatalf("protocolVersion=%q, want %q", result.ProtocolVersion, ProtocolVersion)
	}
	if result.ServerInfo.Name != "octo" {
		t.Fatalf("server name=%q, want octo", result.ServerInfo.Name)
	}
	if result.Capabilities.Tools == nil || result.Capabilities.Resources == nil {
		t.Fatal("expected tools and resources capabilities")
	}
}

func TestServerPingAndNotifications(t *testing.T) {
	s := NewServer()

	input := `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":42,"method":"ping"}` + "\n"
	in := strings.NewReader(input)
	var out bytes.Buffer

	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	if resp.ID != float64(42) {
		t.Fatalf("id=%v, want 42", resp.ID)
	}
	if resp.Error != nil {
		t.Fatalf("unexpected error: %v", resp.Error)
	}
}

func TestServerToolsList(t *testing.T) {
	s := NewServer()

	req := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	in := strings.NewReader(req)
	var out bytes.Buffer

	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}

	data, _ := json.Marshal(resp.Result)
	var res struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}

	if len(res.Tools) != 3 {
		t.Fatalf("expected exactly 3 tools in v2 MCP surface, got %d", len(res.Tools))
	}

	toolMap := make(map[string]bool)
	for _, tool := range res.Tools {
		toolMap[tool.Name] = true
	}

	for _, expected := range []string{"octo_inspect", "octo_run_and_verify", "octo_diagnose"} {
		if !toolMap[expected] {
			t.Fatalf("missing expected tool: %s", expected)
		}
	}

	for _, removed := range []string{"octo_topology", "octo_plan", "octo_verify", "octo_env", "octo_env_check", "octo_preview", "octo_benchmark"} {
		if toolMap[removed] {
			t.Fatalf("unexpected removed tool still registered: %s", removed)
		}
	}

	for _, tool := range res.Tools {
		if tool.Name == "octo_run_and_verify" {
			if _, ok := tool.InputSchema.Properties["sandbox"]; !ok {
				t.Fatal("expected 'sandbox' property in octo_run_and_verify input schema")
			}
			if _, ok := tool.InputSchema.Properties["timeout"]; !ok {
				t.Fatal("expected 'timeout' property in octo_run_and_verify input schema")
			}
		}
	}
}

func TestServerRemovedToolsReturnUnknownError(t *testing.T) {
	s := NewServer()

	for i, removed := range []string{"octo_topology", "octo_plan", "octo_verify", "octo_env_check", "octo_env", "octo_preview", "octo_benchmark"} {
		req := map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      200 + i,
			"method":  "tools/call",
			"params": map[string]interface{}{
				"name":      removed,
				"arguments": map[string]interface{}{},
			},
		}
		data, _ := json.Marshal(req)
		var out bytes.Buffer
		if err := s.Serve(context.Background(), bytes.NewReader(append(data, '\n')), &out); err != nil {
			t.Fatal(err)
		}
		var resp Response
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		resData, _ := json.Marshal(resp.Result)
		var toolRes CallToolResult
		_ = json.Unmarshal(resData, &toolRes)
		if !toolRes.IsError || len(toolRes.Content) == 0 || !strings.Contains(toolRes.Content[0].Text, "unknown tool") {
			t.Fatalf("expected unknown tool error for %s, got: %#v", removed, toolRes)
		}
	}
}

func TestServerToolsCallInspect(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	s := NewServer()
	inspectReq := map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "octo_inspect",
			"arguments": map[string]interface{}{
				"path": root,
			},
		},
	}
	inspectData, _ := json.Marshal(inspectReq)
	var out bytes.Buffer

	if err := s.Serve(context.Background(), bytes.NewReader(append(inspectData, '\n')), &out); err != nil {
		t.Fatal(err)
	}

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("inspect error: %v", resp.Error)
	}
	data1, _ := json.Marshal(resp.Result)
	var toolRes CallToolResult
	_ = json.Unmarshal(data1, &toolRes)
	if toolRes.IsError || len(toolRes.Content) == 0 {
		t.Fatalf("unexpected inspect result: %#v", toolRes)
	}
	if !strings.Contains(toolRes.Content[0].Text, "demo") {
		t.Fatalf("expected output to contain project name 'demo': %s", toolRes.Content[0].Text)
	}
}

func TestServerResources(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nimport \"os\"\nfunc main() { _ = os.Getenv(\"DATABASE_URL\") }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	s := NewServer()

	listReq := `{"jsonrpc":"2.0","id":20,"method":"resources/list"}` + "\n"
	readTopo, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 21, "method": "resources/read",
		"params": map[string]interface{}{"uri": "octo://topology?path=" + root},
	})
	readPlan, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 22, "method": "resources/read",
		"params": map[string]interface{}{"uri": "octo://execution-plan?path=" + root},
	})
	readEnv, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 23, "method": "resources/read",
		"params": map[string]interface{}{"uri": "octo://env?path=" + root},
	})

	input := listReq + string(readTopo) + "\n" + string(readPlan) + "\n" + string(readEnv) + "\n"
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	dec := json.NewDecoder(&out)
	var respList Response
	if err := dec.Decode(&respList); err != nil || respList.Error != nil {
		t.Fatalf("list error: %v %v", err, respList.Error)
	}

	for _, check := range []struct {
		want string
	}{
		{"component:demo"},
		{"go run"},
		{"DATABASE_URL"},
	} {
		var respRead Response
		if err := dec.Decode(&respRead); err != nil || respRead.Error != nil {
			t.Fatalf("read error: %v %v", err, respRead.Error)
		}
		dataRead, _ := json.Marshal(respRead.Result)
		var readResult ReadResourceResult
		_ = json.Unmarshal(dataRead, &readResult)
		if len(readResult.Contents) == 0 || !strings.Contains(readResult.Contents[0].Text, check.want) {
			t.Fatalf("expected resource to contain %q: %#v", check.want, readResult)
		}
	}
}

func TestServerToolsCallRunAndDiagnose(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	s := NewServer()

	diagData, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 30, "method": "tools/call",
		"params": map[string]interface{}{
			"name":      "octo_diagnose",
			"arguments": map[string]interface{}{"path": root},
		},
	})
	runData, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 31, "method": "tools/call",
		"params": map[string]interface{}{
			"name":      "octo_run_and_verify",
			"arguments": map[string]interface{}{"path": root, "detach": true},
		},
	})

	input := string(diagData) + "\n" + string(runData) + "\n"
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	dec := json.NewDecoder(&out)

	var respDiag Response
	if err := dec.Decode(&respDiag); err != nil || respDiag.Error != nil {
		t.Fatalf("diagnose error: %v %v", err, respDiag.Error)
	}
	dataDiag, _ := json.Marshal(respDiag.Result)
	var toolDiag CallToolResult
	_ = json.Unmarshal(dataDiag, &toolDiag)
	if toolDiag.IsError || len(toolDiag.Content) == 0 || !strings.Contains(toolDiag.Content[0].Text, "language") {
		t.Fatalf("unexpected diagnose result: %#v", toolDiag)
	}

	var respRun Response
	if err := dec.Decode(&respRun); err != nil || respRun.Error != nil {
		t.Fatalf("run error: %v %v", err, respRun.Error)
	}
	dataRun, _ := json.Marshal(respRun.Result)
	var toolRun CallToolResult
	_ = json.Unmarshal(dataRun, &toolRun)
	if toolRun.IsError || len(toolRun.Content) == 0 || !strings.Contains(toolRun.Content[0].Text, `"success": true`) {
		t.Fatalf("unexpected run result: %#v", toolRun)
	}
}

func TestServerUnknownMethod(t *testing.T) {
	s := NewServer()

	req := `{"jsonrpc":"2.0","id":99,"method":"foo/bar"}` + "\n"
	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}

	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != CodeMethodNotFound {
		t.Fatalf("error=%#v, want CodeMethodNotFound (%d)", resp.Error, CodeMethodNotFound)
	}
}

func TestServerTargetSelection_RunAndVerify(t *testing.T) {
	root := t.TempDir()
	frontendDir := filepath.Join(root, "frontend")
	serverDir := filepath.Join(root, "server")
	if err := os.MkdirAll(frontendDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(serverDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(`{"name":"frontend","scripts":{"dev":"vite"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(serverDir, "package.json"), []byte(`{"name":"server","scripts":{"start":"node index.js"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	s := NewServer()

	var found Tool
	for _, tool := range DefaultTools() {
		if tool.Name == "octo_run_and_verify" {
			found = tool
			break
		}
	}
	if found.Name == "" {
		t.Fatal("octo_run_and_verify not found in DefaultTools")
	}
	if _, ok := found.InputSchema.Properties["only"]; !ok {
		t.Fatal("expected 'only' property on octo_run_and_verify")
	}
	if _, ok := found.InputSchema.Properties["all"]; !ok {
		t.Fatal("expected 'all' property on octo_run_and_verify")
	}

	// Calling without selectors on multi-target repo -> error listing targets
	noSelData, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]interface{}{
			"name":      "octo_run_and_verify",
			"arguments": map[string]interface{}{"path": root},
		},
	})
	var out bytes.Buffer
	if err := s.Serve(context.Background(), bytes.NewReader(append(noSelData, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	var resp Response
	_ = json.Unmarshal(out.Bytes(), &resp)
	resData, _ := json.Marshal(resp.Result)
	var toolRes CallToolResult
	_ = json.Unmarshal(resData, &toolRes)
	if !toolRes.IsError || !strings.Contains(toolRes.Content[0].Text, "multiple runnable targets detected") {
		t.Fatalf("expected multiple runnable targets error, got: %#v", toolRes)
	}

	// Calling with both only and all -> mutual exclusion error
	mutExData, _ := json.Marshal(map[string]interface{}{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]interface{}{
			"name": "octo_run_and_verify",
			"arguments": map[string]interface{}{
				"path": root, "only": []string{"component:frontend"}, "all": true,
			},
		},
	})
	out.Reset()
	if err := s.Serve(context.Background(), bytes.NewReader(append(mutExData, '\n')), &out); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(out.Bytes(), &resp)
	resData, _ = json.Marshal(resp.Result)
	var mutExRes CallToolResult
	_ = json.Unmarshal(resData, &mutExRes)
	if !mutExRes.IsError || !strings.Contains(mutExRes.Content[0].Text, "cannot combine") {
		t.Fatalf("expected mutual exclusion error, got: %#v", mutExRes)
	}
}

func TestCompactRunFailureOmitsPlanAndDecisions(t *testing.T) {
	report := intelligence.ExecutionReport{
		ProjectName:   "expense-tracker-mern",
		Success:       false,
		ErrorCode:     intelligence.FailurePortConflict,
		FailureReason: "port 3000 is already in use",
		RootCause:     "Another process is listening on TCP port 3000",
		SuggestedFix:  "Stop the conflicting process or assign a different PORT",
		Plan: intelligence.ExecutionPlan{
			ProjectName: "expense-tracker-mern",
			Steps:       []intelligence.ExecutionStep{{ID: "step.1", Phase: intelligence.PhaseStart, Command: "npm start"}},
		},
		Steps: []intelligence.ExecutionStepResult{
			{ID: "component.web.prepare", Status: intelligence.StepSucceeded},
			{ID: "component.web.start", Status: intelligence.StepFailed, Reason: "EADDRINUSE"},
		},
		Decisions: []intelligence.DecisionTraceEntry{{Name: "run_command", Value: "npm start"}},
		LogDir:    "/tmp/octo-logs",
	}

	compact := compactRunFailure(report)
	if compact.Success {
		t.Fatal("expected success=false")
	}
	if len(compact.FailedSteps) != 1 || compact.FailedSteps[0].ID != "component.web.start" {
		t.Fatalf("expected only failed step, got %+v", compact.FailedSteps)
	}
	raw, err := json.Marshal(compact)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{`"plan"`, `"decisions"`, `"topology"`, "component.web.prepare"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("compact failure unexpectedly contained %s: %s", forbidden, text)
		}
	}
	for _, want := range []string{`"project_name":"expense-tracker-mern"`, `"error_code":"PORT_CONFLICT"`, `"log_dir":"/tmp/octo-logs"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("compact failure missing %s: %s", want, text)
		}
	}
}

func TestRunAndVerifyAttachedReturnsSuccessPromptly(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/smoke\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	src := `package main

import (
	"fmt"
	"net/http"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	})
	_ = http.ListenAndServe(":18923", nil)
}
`
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0644); err != nil {
		t.Fatal(err)
	}

	res, err := handleRunAndVerify(context.Background(), map[string]interface{}{
		"path":    root,
		"detach":  false,
		"timeout": 15,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("expected attached verify-only run to succeed promptly instead of timing out, got: %s", res.Content[0].Text)
	}
	if !strings.Contains(res.Content[0].Text, `"verified_startup": true`) || !strings.Contains(res.Content[0].Text, `"success": true`) {
		t.Fatalf("expected verified_startup=true and success=true, got: %s", res.Content[0].Text)
	}
}
