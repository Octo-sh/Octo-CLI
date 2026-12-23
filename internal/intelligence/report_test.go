package intelligence

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecutePlanReportRecordsSuccessfulSteps(t *testing.T) {
	model := ProjectModel{Name: "demo", Confidence: 0.91}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{
			{ID: "component.demo.start", Component: "demo", NodeID: "component:demo", Phase: PhaseStart, Command: "true"},
		},
	}
	report := ExecutePlanReport(context.Background(), model, plan, RuntimeResolver{
		adapters: []RuntimeAdapter{&recordingAdapterForReport{}},
	}, ResolvedEnvironment{Values: map[string]string{}})

	if !report.Success {
		t.Fatalf("report=%+v", report)
	}
	if len(report.Steps) != 1 || report.Steps[0].Status != StepSucceeded {
		t.Fatalf("steps=%+v", report.Steps)
	}
	if report.Steps[0].Adapter != "recording" {
		t.Fatalf("step=%+v", report.Steps)
	}
	if report.Confidence != 0.91 {
		t.Fatalf("confidence=%v", report.Confidence)
	}
}

func TestExecutePlanReportStopsOnFailure(t *testing.T) {
	model := ProjectModel{Name: "demo"}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{
			{ID: "component.demo.start", NodeID: "component:demo", Phase: PhaseStart, Command: "false"},
		},
	}
	report := ExecutePlanReport(context.Background(), model, plan, NewRuntimeResolver(), ResolvedEnvironment{Values: map[string]string{}})
	if report.Success {
		t.Fatal("expected failure")
	}
	if len(report.Steps) != 1 || report.Steps[0].Status != StepFailed {
		t.Fatalf("steps=%v", report.Steps)
	}
	if report.FailureReason == "" {
		t.Fatal("expected failure reason")
	}
}

func TestExecutePlanReportAppliesScopedEnvironmentPerStep(t *testing.T) {
	adapter := &recordingAdapterForReport{}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{
			{ID: "component.api.start", Component: "api", NodeID: "component:api", Phase: PhaseStart, Command: "true", WorkDir: "apps/api"},
			{ID: "component.web.start", Component: "web", NodeID: "component:web", Phase: PhaseStart, Command: "true", WorkDir: "apps/web"},
		},
	}
	env := ResolvedEnvironment{
		Values: map[string]string{"SHARED": "root"},
		ScopedValues: map[string]map[string]string{
			"apps/api": {"SHARED": "api", "API_ONLY": "api-value"},
			"apps/web": {"SHARED": "web", "WEB_ONLY": "web-value"},
		},
	}

	report := ExecutePlanReport(context.Background(), ProjectModel{Name: "demo"}, plan, RuntimeResolver{
		adapters: []RuntimeAdapter{adapter},
	}, env)
	if !report.Success {
		t.Fatalf("report=%+v", report)
	}

	if got := adapter.seen["component.api.start"]["SHARED"]; got != "api" {
		t.Fatalf("api shared=%q, want api", got)
	}
	if got := adapter.seen["component.api.start"]["API_ONLY"]; got != "api-value" {
		t.Fatalf("api-only=%q, want api-value", got)
	}
	if _, ok := adapter.seen["component.api.start"]["WEB_ONLY"]; ok {
		t.Fatal("web-only variable leaked into api step")
	}

	if got := adapter.seen["component.web.start"]["SHARED"]; got != "web" {
		t.Fatalf("web shared=%q, want web", got)
	}
	if got := adapter.seen["component.web.start"]["WEB_ONLY"]; got != "web-value" {
		t.Fatalf("web-only=%q, want web-value", got)
	}
	if _, ok := adapter.seen["component.web.start"]["API_ONLY"]; ok {
		t.Fatal("api-only variable leaked into web step")
	}
}

type recordingAdapterForReport struct {
	seen     map[string]map[string]string
	executed []ExecutionStep
}

func (a *recordingAdapterForReport) Name() string                     { return "recording" }
func (a *recordingAdapterForReport) Supports(step ExecutionStep) bool { return true }
func (a *recordingAdapterForReport) Execute(_ context.Context, step ExecutionStep, env ResolvedEnvironment) error {
	a.executed = append(a.executed, step)
	if a.seen == nil {
		a.seen = make(map[string]map[string]string)
	}
	values := make(map[string]string, len(env.Values))
	for key, value := range env.Values {
		values[key] = value
	}
	a.seen[step.ID] = values
	return nil
}

func TestExecutePlanReportFallsBackToNextEvidenceBackedCandidate(t *testing.T) {
	adapter := &fallbackAdapterForReport{}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{{
			ID: "component.demo.start", Component: "demo", NodeID: "component:demo", Phase: PhaseStart,
			Command: "bad-command", SelectedCandidate: "bad",
			Candidates: []ExecutionCandidate{
				{ID: "bad", Command: "bad-command", Confidence: 0.95},
				{ID: "good", Command: "good-command", Confidence: 0.80},
			},
		}},
	}
	report := ExecutePlanReport(context.Background(), ProjectModel{Name: "demo"}, plan, RuntimeResolver{
		adapters: []RuntimeAdapter{adapter},
	}, ResolvedEnvironment{Values: map[string]string{}})
	if !report.Success {
		t.Fatalf("report=%+v", report)
	}
	if len(report.Failures) != 1 || report.Failures[0].CandidateID != "bad" {
		t.Fatalf("failures=%+v", report.Failures)
	}
	if report.Failures[0].Classification != FailureClassMissingDependency {
		t.Fatalf("expected failure classification %q, got %q", FailureClassMissingDependency, report.Failures[0].Classification)
	}
	if len(report.Steps) != 2 || report.Steps[0].Status != StepFailed || report.Steps[1].Status != StepSucceeded {
		t.Fatalf("steps=%+v", report.Steps)
	}
	if report.Steps[1].CandidateID != "good" {
		t.Fatalf("steps=%+v", report.Steps)
	}
	if len(report.Decisions) != 2 {
		t.Fatalf("decisions=%+v", report.Decisions)
	}
	if report.Decisions[0].Outcome != "failed" || report.Decisions[1].Outcome != "succeeded" {
		t.Fatalf("decision outcomes=%+v", report.Decisions)
	}
}

type fallbackAdapterForReport struct{}

func (a *fallbackAdapterForReport) Name() string                     { return "fallback-test" }
func (a *fallbackAdapterForReport) Supports(step ExecutionStep) bool { return step.Command != "" }
func (a *fallbackAdapterForReport) Execute(_ context.Context, step ExecutionStep, _ ResolvedEnvironment) error {
	if step.Command == "bad-command" {
		return fmt.Errorf("candidate rejected: cannot find module 'express'")
	}
	return nil
}

type mockStartableAdapter struct {
	startedProcess *mockRunningProcess
}

func (m *mockStartableAdapter) Name() string                     { return "mock-startable" }
func (m *mockStartableAdapter) Supports(step ExecutionStep) bool { return step.Command != "" }
func (m *mockStartableAdapter) Execute(_ context.Context, step ExecutionStep, _ ResolvedEnvironment) error {
	if step.Command == "failing-command" {
		return fmt.Errorf("step execution failed")
	}
	return nil
}
func (m *mockStartableAdapter) Start(_ context.Context, step ExecutionStep, _ ResolvedEnvironment) (RunningProcess, error) {
	proc := &mockRunningProcess{pid: 4242}
	m.startedProcess = proc
	return proc, nil
}

type mockRunningProcess struct {
	pid     int
	stopped bool
}

func (p *mockRunningProcess) Wait() error { return nil }
func (p *mockRunningProcess) Stop() error {
	p.stopped = true
	return nil
}
func (p *mockRunningProcess) GracefulStop(_ time.Duration) error {
	return p.Stop()
}
func (p *mockRunningProcess) Pid() int      { return p.pid }
func (p *mockRunningProcess) IsAlive() bool { return !p.stopped }

func TestExecutePlanReportDetachedMode(t *testing.T) {
	adapter := &mockStartableAdapter{}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{{
			ID: "component.web.start", Component: "web", Phase: PhaseStart,
			Command: "run-server", LongRunning: true,
		}},
	}
	report := ExecutePlanReportWithOptions(context.Background(), ProjectModel{Name: "demo"}, plan, RuntimeResolver{
		adapters: []RuntimeAdapter{adapter},
	}, ResolvedEnvironment{Values: map[string]string{}}, ExecutionOptions{Detach: true})

	if !report.Success {
		t.Fatalf("expected success, got failure: %s", report.FailureReason)
	}
	if len(report.ActiveProcesses) != 1 {
		t.Fatalf("active processes=%d, want 1", len(report.ActiveProcesses))
	}
	if report.ActiveProcesses[0].PID != 4242 {
		t.Fatalf("pid=%d, want 4242", report.ActiveProcesses[0].PID)
	}
	if adapter.startedProcess.stopped {
		t.Fatal("detached process should not be stopped after successful start")
	}

	tmp := t.TempDir()
	if err := SaveDetachedState(tmp, report); err != nil {
		t.Fatalf("SaveDetachedState failed: %v", err)
	}
}

func TestExecutePlanReportTeardownOnPartialFailure(t *testing.T) {
	adapter := &mockStartableAdapter{}
	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{
			{
				ID: "component.web.start", Component: "web", Phase: PhaseStart,
				Command: "run-server", LongRunning: true,
			},
			{
				ID: "component.worker.start", Component: "worker", Phase: PhaseStart,
				Command: "failing-command", LongRunning: false,
			},
		},
	}
	report := ExecutePlanReportWithOptions(context.Background(), ProjectModel{Name: "demo"}, plan, RuntimeResolver{
		adapters: []RuntimeAdapter{adapter},
	}, ResolvedEnvironment{Values: map[string]string{}}, ExecutionOptions{})

	if report.Success {
		t.Fatal("expected execution to fail")
	}
	if !report.TeardownPerformed {
		t.Fatal("expected teardown to be performed on partial failure")
	}
	if adapter.startedProcess == nil || !adapter.startedProcess.stopped {
		t.Fatal("expected previously started background process to be stopped during teardown")
	}
}

func TestTeardownExecutionCleanWrapUp(t *testing.T) {
	tmp := t.TempDir()
	octoDir := filepath.Join(tmp, ".octo")
	if err := os.MkdirAll(octoDir, 0755); err != nil {
		t.Fatalf("failed to create .octo dir: %v", err)
	}
	procFile := filepath.Join(octoDir, "processes.json")
	if err := os.WriteFile(procFile, []byte(`{"demo": [1234]}`), 0644); err != nil {
		t.Fatalf("failed to write process file: %v", err)
	}

	proc1 := &mockRunningProcess{pid: 1001}
	proc2 := &mockRunningProcess{pid: 1002}
	running := []RunningProcess{proc1, proc2}

	model := ProjectModel{
		Name: "demo",
		Root: tmp,
	}
	plan := ExecutionPlan{ProjectName: "demo", Root: tmp}

	summary := TeardownExecution(model, plan, running, ExecutionOptions{})

	if !proc1.stopped {
		t.Fatal("expected proc1 to be stopped")
	}
	if !proc2.stopped {
		t.Fatal("expected proc2 to be stopped")
	}
	if summary.ProcessesStopped != 2 {
		t.Fatalf("expected 2 processes stopped, got %d", summary.ProcessesStopped)
	}
	if !summary.StateCleaned {
		t.Fatal("expected StateCleaned to be true")
	}
	if _, err := os.Stat(procFile); !os.IsNotExist(err) {
		t.Fatal("expected .octo/processes.json to be deleted")
	}
}

func TestAppendPassthroughArgs(t *testing.T) {
	tests := []struct {
		name     string
		command  string
		args     []string
		expected string
	}{
		{
			name:     "no args",
			command:  "cargo run",
			args:     nil,
			expected: "cargo run",
		},
		{
			name:     "cargo run adds double dash",
			command:  "cargo run",
			args:     []string{"GET", "https://httpbin.org/get"},
			expected: "cargo run -- GET https://httpbin.org/get",
		},
		{
			name:     "cargo run preserves existing double dash",
			command:  "cargo run -- --quiet",
			args:     []string{"foo"},
			expected: "cargo run -- --quiet foo",
		},
		{
			name:     "npm start adds double dash",
			command:  "npm start",
			args:     []string{"--port", "4000"},
			expected: "npm start -- --port 4000",
		},
		{
			name:     "go run direct append",
			command:  "go run .",
			args:     []string{"serve", "--config", "test.json"},
			expected: "go run . serve --config test.json",
		},
		{
			name:     "escapes spaces in arguments",
			command:  "python main.py",
			args:     []string{"--title", "Hello World"},
			expected: "python main.py --title \"Hello World\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := AppendPassthroughArgs(tt.command, tt.args)
			if actual != tt.expected {
				t.Fatalf("AppendPassthroughArgs(%q, %v) = %q; want %q", tt.command, tt.args, actual, tt.expected)
			}
		})
	}
}

func TestExecutePlanReportAppendsPassthroughArgs(t *testing.T) {
	adapter := &recordingAdapterForReport{}
	plan := ExecutionPlan{
		ProjectName: "cli-app",
		Steps: []ExecutionStep{
			{
				ID: "component.cli.start", Component: "cli", Phase: PhaseStart,
				Command: "cargo run",
			},
		},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		ProjectModel{Name: "cli-app"},
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{Args: []string{"GET", "https://api.test"}},
	)

	if !report.Success {
		t.Fatalf("expected success, got %v", report.FailureReason)
	}
	if len(adapter.executed) != 1 {
		t.Fatalf("expected 1 executed step, got %d", len(adapter.executed))
	}
	wantCmd := "cargo run -- GET https://api.test"
	if adapter.executed[0].Command != wantCmd {
		t.Fatalf("executed command = %q, want %q", adapter.executed[0].Command, wantCmd)
	}
}

// Stop must use the live adapter handle and join its wait path, not a saved PID.
func TestStopActiveProcessesUsesRuntimeHandleAndWaits(t *testing.T) {
	process := &teardownRecordingProcess{}
	report := ExecutionReport{
		ActiveProcesses:  []ActiveProcess{{PID: 0}},
		runningProcesses: []RunningProcess{process},
	}
	if err := StopActiveProcesses(report); err != nil {
		t.Fatal(err)
	}
	if !process.stopped || !process.waited {
		t.Fatalf("stop=%v wait=%v", process.stopped, process.waited)
	}
}

type teardownRecordingProcess struct {
	stopped, waited bool
	stopErr         error
}

func (p *teardownRecordingProcess) Pid() int                         { return 0 }
func (p *teardownRecordingProcess) Stop() error                      { p.stopped = true; return p.stopErr }
func (p *teardownRecordingProcess) GracefulStop(time.Duration) error { return p.Stop() }
func (p *teardownRecordingProcess) Wait() error {
	if !p.stopped {
		return fmt.Errorf("Wait called before Stop")
	}
	p.waited = true
	return fmt.Errorf("expected killed-process exit status")
}

func TestStopActiveProcessesReportsStopFailure(t *testing.T) {
	process := &teardownRecordingProcess{stopErr: fmt.Errorf("tree termination failed")}
	err := StopActiveProcesses(ExecutionReport{runningProcesses: []RunningProcess{process}})
	if err == nil {
		t.Fatal("expected teardown error")
	}
	if process.waited {
		t.Fatal("must not block in Wait after a failed Stop")
	}
}

func TestStopActiveProcessesRejectsPIDOnlyReport(t *testing.T) {
	if err := StopActiveProcesses(ExecutionReport{ActiveProcesses: []ActiveProcess{{PID: 4242}}}); err == nil {
		t.Fatal("PID metadata cannot provide safe adapter teardown")
	}
}

type mockGoExitingProcess struct {
	alive   bool
	waitErr error
	output  string
}

func (p *mockGoExitingProcess) Pid() int                         { return 9999 }
func (p *mockGoExitingProcess) Stop() error                      { return nil }
func (p *mockGoExitingProcess) GracefulStop(time.Duration) error { return nil }
func (p *mockGoExitingProcess) Wait() error                      { return p.waitErr }
func (p *mockGoExitingProcess) IsAlive() bool                    { return p.alive }
func (p *mockGoExitingProcess) LastOutput() string               { return p.output }

type mockGoStartableAdapter struct {
	proc RunningProcess
}

func (a *mockGoStartableAdapter) Name() string                     { return "mock-go" }
func (a *mockGoStartableAdapter) Supports(step ExecutionStep) bool { return true }
func (a *mockGoStartableAdapter) Execute(ctx context.Context, step ExecutionStep, env ResolvedEnvironment) error {
	return nil
}
func (a *mockGoStartableAdapter) Start(ctx context.Context, step ExecutionStep, env ResolvedEnvironment) (RunningProcess, error) {
	return a.proc, nil
}

func TestExecutePlanReportGoComponentCrashesDuringLiveness(t *testing.T) {
	proc := &mockGoExitingProcess{
		alive:   false,
		waitErr: fmt.Errorf("exit status 1"),
		output:  "listen tcp :8080: bind: address already in use",
	}
	adapter := &mockGoStartableAdapter{proc: proc}

	model := ProjectModel{
		Name:     "backend",
		Language: "Go",
		Components: []Component{{
			Name:       "backend",
			Path:       ".",
			Language:   "Go",
			RunCommand: "go run .",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "backend",
		Steps: []ExecutionStep{{
			ID:          "component.backend.start",
			Component:   "backend",
			NodeID:      "component:backend",
			Phase:       PhaseStart,
			Command:     "go run .",
			LongRunning: true,
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{},
	)

	if report.Success {
		t.Fatal("expected report.Success to be false for Go component that crashed during liveness")
	}
	if report.FailureReason == "" {
		t.Fatal("expected report.FailureReason to be set")
	}
	if len(report.Failures) == 0 {
		t.Fatal("expected at least 1 recorded failure")
	}
	if report.Failures[0].Classification != FailureClassPortConflict {
		t.Fatalf("expected FailureClassPortConflict, got %q", report.Failures[0].Classification)
	}
}

func TestVerifyProcessLiveness(t *testing.T) {
	t.Run("alive through window", func(t *testing.T) {
		proc := &mockGoExitingProcess{alive: true}
		window := 60 * time.Millisecond
		start := time.Now()
		err := verifyProcessLiveness(context.Background(), proc, window)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if elapsed < 40*time.Millisecond {
			t.Fatalf("expected to wait approximately full window, took %v", elapsed)
		}
	})

	t.Run("dies non-zero mid-window", func(t *testing.T) {
		proc := &mockGoExitingProcess{
			alive:   false,
			waitErr: fmt.Errorf("exit status 1"),
			output:  "fatal: syntax error on line 42",
		}
		err := verifyProcessLiveness(context.Background(), proc, 100*time.Millisecond)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "fatal: syntax error on line 42") {
			t.Fatalf("expected recent output in error, got %q", err.Error())
		}
		if errors.Is(err, ErrProcessExitedCleanly) {
			t.Fatal("expected non-clean exit error")
		}
	})

	t.Run("exits 0 mid-window", func(t *testing.T) {
		proc := &mockGoExitingProcess{
			alive:   false,
			waitErr: nil,
		}
		err := verifyProcessLiveness(context.Background(), proc, 100*time.Millisecond)
		if !errors.Is(err, ErrProcessExitedCleanly) {
			t.Fatalf("expected ErrProcessExitedCleanly, got %v", err)
		}
	})
}

func TestExecutePlanReportPortlessProcessExitsCleanly(t *testing.T) {
	proc := &mockGoExitingProcess{
		alive:   false,
		waitErr: nil,
	}
	adapter := &mockGoStartableAdapter{proc: proc}

	model := ProjectModel{
		Name:     "tool",
		Language: "Node",
		Components: []Component{{
			Name:       "tool",
			Path:       ".",
			Language:   "Node",
			RunCommand: "npm run start",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "tool",
		Steps: []ExecutionStep{{
			ID:          "component.tool.start",
			Component:   "tool",
			NodeID:      "component:tool",
			Phase:       PhaseStart,
			Command:     "npm run start",
			LongRunning: true,
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{},
	)

	if !report.Success {
		t.Fatalf("expected report.Success = true, got failure: %s", report.FailureReason)
	}
	if len(report.ActiveProcesses) != 0 {
		t.Fatalf("expected 0 active processes for clean-exited process, got %d", len(report.ActiveProcesses))
	}
	foundCleanNote := false
	for _, note := range report.Notes {
		if strings.Contains(note, "exited cleanly (code 0) during the startup window") {
			foundCleanNote = true
			break
		}
	}
	if !foundCleanNote {
		t.Fatalf("expected clean exit note in report.Notes, got %+v", report.Notes)
	}
}

func TestExecutePlanReportPortlessProcessExitsNonZero(t *testing.T) {
	proc := &mockGoExitingProcess{
		alive:   false,
		waitErr: fmt.Errorf("exit status 1"),
		output:  "Vite dev server failed to resolve entrypoint",
	}
	adapter := &mockGoStartableAdapter{proc: proc}

	model := ProjectModel{
		Name:     "frontend",
		Language: "Node",
		Components: []Component{{
			Name:       "frontend",
			Path:       ".",
			Language:   "Node",
			RunCommand: "pnpm dev",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "frontend",
		Steps: []ExecutionStep{{
			ID:          "component.frontend.start",
			Component:   "frontend",
			NodeID:      "component:frontend",
			Phase:       PhaseStart,
			Command:     "pnpm dev",
			LongRunning: true,
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{},
	)

	if report.Success {
		t.Fatal("expected report.Success to be false for process that failed during startup window")
	}
	if !strings.Contains(report.FailureReason, "Vite dev server failed to resolve entrypoint") {
		t.Fatalf("expected recent output in failure reason, got %q", report.FailureReason)
	}
}

func TestExtractListeningPorts(t *testing.T) {
	cases := []struct {
		log  string
		want []int
	}{
		{
			log:  "  ➜  Local:   http://localhost:5173/\n  ➜  Network: use --host to expose",
			want: []int{5173},
		},
		{
			log:  " * Running on http://127.0.0.1:5000 (Press CTRL+C to quit)",
			want: []int{5000},
		},
		{
			log:  "Server is listening on port 3000",
			want: []int{3000},
		},
		{
			log:  "[Gogs] ... Listen: http://0.0.0.0:3000",
			want: []int{3000},
		},
		{
			log:  "Node-RED ... Server now running at http://127.0.0.1:1880/",
			want: []int{1880},
		},
	}
	for _, tc := range cases {
		got := extractListeningPorts(tc.log)
		if len(got) == 0 {
			t.Fatalf("expected port from log %q, got none", tc.log)
		}
		if got[0] != tc.want[0] {
			t.Fatalf("expected port %d, got %v", tc.want[0], got)
		}
	}
}

func TestDetectFatalLogError(t *testing.T) {
	cases := []struct {
		log  string
		want bool
	}{
		{log: "panic: runtime error: invalid memory address", want: true},
		{log: "listen tcp :8080: bind: address already in use", want: true},
		{log: "Traceback (most recent call last):\n  File 'app.py', line 1", want: true},
		{log: "FATAL: cannot connect to database", want: true},
		{log: "Server started successfully on port 8080", want: false},
	}
	for _, tc := range cases {
		got := detectFatalLogError(tc.log)
		if (got != "") != tc.want {
			t.Fatalf("detectFatalLogError(%q) = %q, want detected=%v", tc.log, got, tc.want)
		}
	}
}

func TestPortlessProcessStartedNotConfirmedNoLock(t *testing.T) {
	proc := &mockGoExitingProcess{
		alive:  true,
		output: "worker process running in background...",
	}
	adapter := &mockGoStartableAdapter{proc: proc}

	model := ProjectModel{
		Name:     "worker",
		Language: "Node",
		Components: []Component{{
			Name: "worker", Path: ".", Language: "Node", RunCommand: "node worker.js",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "worker",
		Steps: []ExecutionStep{{
			ID:          "component.worker.start",
			Component:   "worker",
			NodeID:      "component:worker",
			Phase:       PhaseStart,
			Command:     "node worker.js",
			LongRunning: true,
			Candidates: []ExecutionCandidate{{
				ID: "node.entry", Command: "node worker.js",
			}},
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{Detach: true},
	)

	if !report.Success {
		t.Fatalf("expected report.Success to be true, got failure: %s", report.FailureReason)
	}
	if report.VerifiedStartup {
		t.Fatal("expected report.VerifiedStartup to be false for unconfirmed portless process")
	}
	if len(report.Steps) != 1 || report.Steps[0].Status != StepStartedNotConfirmed {
		t.Fatalf("expected step status 'started, not confirmed', got %+v", report.Steps)
	}

	// Verify that RecordVerifiedStrategiesWithLock does NOT save lock
	tmp := t.TempDir()
	lock := OctoLock{Project: "worker"}
	updatedLock, err := RecordVerifiedStrategiesWithLock(tmp, model, plan, report, lock)
	if err != nil {
		t.Fatal(err)
	}
	if len(updatedLock.Strategies) != 0 {
		t.Fatalf("expected 0 strategies saved in lock for unconfirmed process, got %d", len(updatedLock.Strategies))
	}
	if _, err := os.Stat(filepath.Join(tmp, ".octo.lock")); !os.IsNotExist(err) {
		t.Fatal("expected .octo.lock not to be created for unconfirmed process")
	}
}

func TestPortlessProcessDiscoveredPortVerified(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	proc := &mockGoExitingProcess{
		alive:  true,
		output: fmt.Sprintf("  ➜  Local:   http://localhost:%d/\n", port),
	}
	adapter := &mockGoStartableAdapter{proc: proc}

	model := ProjectModel{
		Name:     "web",
		Language: "Node",
		Components: []Component{{
			Name: "web", Path: ".", Language: "Node", RunCommand: "npm start",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "web",
		Steps: []ExecutionStep{{
			ID:          "component.web.start",
			Component:   "web",
			NodeID:      "component:web",
			Phase:       PhaseStart,
			Command:     "npm start",
			LongRunning: true,
			Candidates: []ExecutionCandidate{{
				ID: "npm.start", Command: "npm start",
			}},
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{adapter}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{Detach: true},
	)

	if !report.Success {
		t.Fatalf("expected success, got %s", report.FailureReason)
	}
	if !report.VerifiedStartup {
		t.Fatal("expected report.VerifiedStartup to be true when port is discovered and probed")
	}
	if len(report.ActiveProcesses) != 1 || !report.ActiveProcesses[0].Verified || report.ActiveProcesses[0].Port != port {
		t.Fatalf("expected verified active process on port %d, got %+v", port, report.ActiveProcesses)
	}
}

type mockDelayedLogProcess struct {
	mu      sync.Mutex
	alive   bool
	waitErr error
	output  string
}

func (p *mockDelayedLogProcess) Pid() int                         { return 9998 }
func (p *mockDelayedLogProcess) Stop() error                      { return nil }
func (p *mockDelayedLogProcess) GracefulStop(time.Duration) error { return nil }
func (p *mockDelayedLogProcess) Wait() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waitErr
}
func (p *mockDelayedLogProcess) IsAlive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.alive
}
func (p *mockDelayedLogProcess) LastOutput() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.output
}
func (p *mockDelayedLogProcess) AppendOutput(s string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.output += s
}

func TestPortlessProcessSlowLogPortDiscovery(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	proc := &mockDelayedLogProcess{
		alive:  true,
		output: " * Debug mode: off\n",
	}
	timer := time.AfterFunc(portlessStabilityWindow+300*time.Millisecond, func() {
		proc.AppendOutput(fmt.Sprintf(" * Running on http://127.0.0.1:%d\n", port))
	})
	defer timer.Stop()

	model := ProjectModel{
		Name:     "flask-demo",
		Language: "Python",
		Components: []Component{{
			Name: "flask-demo", Path: ".", Language: "Python", RunCommand: ".venv/bin/python -m flask run",
		}},
	}
	plan := ExecutionPlan{
		ProjectName: "flask-demo",
		Steps: []ExecutionStep{{
			ID:          "component.flask-demo.start",
			Component:   "flask-demo",
			NodeID:      "component:flask-demo",
			Phase:       PhaseStart,
			Command:     ".venv/bin/python -m flask run",
			LongRunning: true,
			Candidates: []ExecutionCandidate{{
				ID: "python.flask", Command: ".venv/bin/python -m flask run",
			}},
		}},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{&mockGoStartableAdapter{proc: proc}}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{Detach: true},
	)

	if !report.Success {
		t.Fatalf("expected success, got %s", report.FailureReason)
	}
	if !report.VerifiedStartup {
		t.Fatal("expected report.VerifiedStartup to be true when port appears after stability window")
	}
	if len(report.ActiveProcesses) != 1 || !report.ActiveProcesses[0].Verified || report.ActiveProcesses[0].Port != port {
		t.Fatalf("expected verified active process on port %d, got %+v", port, report.ActiveProcesses)
	}
}

func TestDiscoverPortFromLogsFatalErrorAfterDelay(t *testing.T) {
	proc := &mockDelayedLogProcess{
		alive:  true,
		output: "starting server...\n",
	}
	timer := time.AfterFunc(150*time.Millisecond, func() {
		proc.AppendOutput("FATAL: configuration file missing\n")
	})
	defer timer.Stop()

	port, fatalErr, exitErr := discoverPortFromLogs(context.Background(), proc, ExecutionStep{ID: "app.start"}, 2*time.Second)
	if exitErr != nil {
		t.Fatalf("unexpected exitErr: %v", exitErr)
	}
	if port != 0 {
		t.Fatalf("expected port 0 on fatal error, got %d", port)
	}
	if !strings.Contains(fatalErr, "FATAL:") {
		t.Fatalf("expected fatal error to be detected, got %q", fatalErr)
	}
}

type mockMultiComponentAdapter struct {
	procs map[string]RunningProcess
}

func (m *mockMultiComponentAdapter) Name() string                     { return "mock-multi" }
func (m *mockMultiComponentAdapter) Supports(step ExecutionStep) bool { return true }
func (m *mockMultiComponentAdapter) Execute(_ context.Context, _ ExecutionStep, _ ResolvedEnvironment) error {
	return nil
}
func (m *mockMultiComponentAdapter) Start(_ context.Context, step ExecutionStep, _ ResolvedEnvironment) (RunningProcess, error) {
	if p, ok := m.procs[step.ID]; ok {
		return p, nil
	}
	return &mockGoExitingProcess{alive: true}, nil
}

func TestMultiComponentPartialVerification(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	uiPort := ln.Addr().(*net.TCPAddr).Port

	uiProc := &mockGoExitingProcess{alive: true}
	backendProc := &mockGoExitingProcess{alive: true, output: "worker running without port"}

	mockMulti := &mockMultiComponentAdapter{
		procs: map[string]RunningProcess{
			"component.ui.start":      uiProc,
			"component.backend.start": backendProc,
		},
	}

	model := ProjectModel{
		Name:     "monorepo",
		Language: "Node",
		Components: []Component{
			{Name: "ui", Path: "ui", Language: "Node"},
			{Name: "backend", Path: "backend", Language: "Go"},
		},
	}
	plan := ExecutionPlan{
		ProjectName: "monorepo",
		Ports:       []PortAssignment{{Component: "ui", Requested: uiPort, Resolved: uiPort}},
		Steps: []ExecutionStep{
			{
				ID:          "component.ui.start",
				Component:   "ui",
				NodeID:      "component:ui",
				Phase:       PhaseStart,
				Command:     "npm start",
				LongRunning: true,
				Candidates:  []ExecutionCandidate{{ID: "ui.start", Command: "npm start"}},
			},
			{
				ID:          "component.backend.start",
				Component:   "backend",
				NodeID:      "component:backend",
				Phase:       PhaseStart,
				Command:     "go run .",
				LongRunning: true,
				Candidates:  []ExecutionCandidate{{ID: "backend.start", Command: "go run ."}},
			},
		},
	}

	report := ExecutePlanReportWithOptions(
		context.Background(),
		model,
		plan,
		RuntimeResolver{adapters: []RuntimeAdapter{mockMulti}},
		ResolvedEnvironment{Values: map[string]string{}},
		ExecutionOptions{Detach: true},
	)

	if !report.Success {
		t.Fatalf("expected success, got %s", report.FailureReason)
	}
	if report.VerifiedStartup {
		t.Fatal("expected report.VerifiedStartup to be false because backend was unconfirmed")
	}

	foundPartialNote := false
	for _, n := range report.Notes {
		if strings.Contains(n, "partially verified") && strings.Contains(n, "ui") && strings.Contains(n, "backend") {
			foundPartialNote = true
			break
		}
	}
	if !foundPartialNote {
		t.Fatalf("expected partial verification note in report.Notes, got %+v", report.Notes)
	}

	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "ui"), 0o755)
	lock := OctoLock{Project: "monorepo"}
	updatedLock, err := RecordVerifiedStrategiesWithLock(tmp, model, plan, report, lock)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range updatedLock.Strategies {
		if s.Component == "backend" {
			t.Fatal("backend must NOT be recorded in verified strategies")
		}
	}
	foundUI := false
	for _, s := range updatedLock.Strategies {
		if s.Component == "ui" {
			foundUI = true
		}
	}
	if !foundUI {
		t.Fatal("expected UI to be recorded in verified strategies")
	}
}



