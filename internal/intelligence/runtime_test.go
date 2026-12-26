package intelligence

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type recordingAdapter struct {
	name  string
	seen  []string
	match func(ExecutionStep) bool
}

func (a *recordingAdapter) Name() string { return a.name }
func (a *recordingAdapter) Supports(step ExecutionStep) bool { return a.match(step) }
func (a *recordingAdapter) Execute(ctx context.Context, step ExecutionStep, env ResolvedEnvironment) error {
	a.seen = append(a.seen, step.ID)
	return nil
}

func TestRuntimeResolverSelectsComposeBeforeShell(t *testing.T) {
	resolver := NewRuntimeResolver()

	compose, err := resolver.Resolve(ExecutionStep{
		ID: "service.postgres.start",
		Command: "docker compose -f compose.yaml up -d postgres",
	})
	if err != nil {
		t.Fatal(err)
	}
	if compose.Name() != "compose" {
		t.Fatalf("adapter=%q, want compose", compose.Name())
	}

	shell, err := resolver.Resolve(ExecutionStep{
		ID: "component.api.start",
		Command: "npm run dev",
	})
	if err != nil {
		t.Fatal(err)
	}
	if shell.Name() != "shell" {
		t.Fatalf("adapter=%q, want shell", shell.Name())
	}
}

func TestRuntimeResolverRejectsUnsupportedStep(t *testing.T) {
	resolver := RuntimeResolver{}
	_, err := resolver.Resolve(ExecutionStep{ID: "unknown", Command: ""})
	if err == nil {
		t.Fatal("expected unsupported step error")
	}
}

func TestExecutePlanFollowsDependencyOrder(t *testing.T) {
	adapter := &recordingAdapter{
		name: "test",
		match: func(step ExecutionStep) bool { return step.Command != "" },
	}
	resolver := RuntimeResolver{adapters: []RuntimeAdapter{adapter}}

	plan := ExecutionPlan{
		ProjectName: "demo",
		Steps: []ExecutionStep{
			{ID: "component.api.start", Command: "api"},
			{ID: "component.web.start", Command: "web", DependsOn: []string{"component.api.start"}},
		},
	}

	if err := ExecutePlan(context.Background(), plan, resolver, ResolvedEnvironment{Values: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if len(adapter.seen) != 2 {
		t.Fatalf("executed=%v", adapter.seen)
	}
	if adapter.seen[0] != "component.api.start" || adapter.seen[1] != "component.web.start" {
		t.Fatalf("execution order=%v", adapter.seen)
	}
}

func TestAdaptersDoNotClaimEmptyCommands(t *testing.T) {
	step := ExecutionStep{ID: "prepare"}
	if (ShellAdapter{}).Supports(step) {
		t.Fatal("shell adapter must not claim empty command")
	}
	if (ComposeAdapter{}).Supports(step) {
		t.Fatal("compose adapter must not claim empty command")
	}
}


func TestResolvedEnvironmentForStepAppliesScopedValues(t *testing.T) {
	env := ResolvedEnvironment{
		Values: map[string]string{"SHARED": "root", "ROOT_ONLY": "root-value"},
		ScopedValues: map[string]map[string]string{
			"apps/web": {"SHARED": "web", "WEB_ONLY": "web-value"},
		},
	}
	stepEnv := env.ForStep(ExecutionStep{WorkDir: "apps/web"})
	if stepEnv.Values["SHARED"] != "web" || stepEnv.Values["ROOT_ONLY"] != "root-value" || stepEnv.Values["WEB_ONLY"] != "web-value" {
		t.Fatalf("step environment=%v", stepEnv.Values)
	}

	other := env.ForStep(ExecutionStep{WorkDir: "apps/api"})
	if other.Values["WEB_ONLY"] != "" || other.Values["SHARED"] != "root" {
		t.Fatalf("unrelated component environment leaked: %v", other.Values)
	}
}

func TestCreateShellCmdCrossPlatform(t *testing.T) {
	cmd := createShellCmd("echo hello")
	if runtime.GOOS == "windows" {
		if filepath.Base(cmd.Path) != "cmd" && filepath.Base(cmd.Path) != "cmd.exe" {
			t.Fatalf("expected cmd on Windows, got %q", cmd.Path)
		}
		if len(cmd.Args) < 3 || cmd.Args[1] != "/C" {
			t.Fatalf("expected /C argument on Windows, got %v", cmd.Args)
		}
	} else {
		if filepath.Base(cmd.Path) != "sh" {
			t.Fatalf("expected sh on non-Windows, got %q", cmd.Path)
		}
		if len(cmd.Args) < 3 || cmd.Args[1] != "-c" {
			t.Fatalf("expected -c argument on non-Windows, got %v", cmd.Args)
		}
	}
}

func TestDefaultLogDir(t *testing.T) {
	temp := t.TempDir()
	logDir := DefaultLogDir(temp)
	if !strings.HasPrefix(logDir, filepath.Clean(os.TempDir())) {
		t.Fatalf("expected log dir under os.TempDir(), got %s", logDir)
	}
	if !strings.Contains(logDir, "octo-logs") {
		t.Fatalf("expected log dir to contain octo-logs, got %s", logDir)
	}
}

func TestTailBuffer(t *testing.T) {
	tb := newTailBuffer(30)
	_, _ = tb.Write([]byte("line 1\n"))
	_, _ = tb.Write([]byte("line 2\n"))
	_, _ = tb.Write([]byte("line 3\n"))
	_, _ = tb.Write([]byte("line 4\n"))
	_, _ = tb.Write([]byte("line 5\n"))

	if len(tb.buf) > 30 {
		t.Fatalf("expected buffer length <= 30, got %d", len(tb.buf))
	}
	last := tb.LastLines(2)
	if !strings.Contains(last, "line 5") {
		t.Fatalf("expected last lines to contain line 5, got %q", last)
	}
}

func TestShellAdapterStartNoRepoLogClutter(t *testing.T) {
	temp := t.TempDir()
	adapter := ShellAdapter{}
	step := ExecutionStep{
		ID:        "component.web.start",
		Component: "web",
		Command:   "echo starting-web-server",
		WorkDir:   temp,
		Phase:     PhaseStart,
	}

	proc, err := adapter.Start(context.Background(), step, ResolvedEnvironment{})
	if err != nil {
		t.Fatalf("failed to start step: %v", err)
	}
	_ = proc.Wait()

	// Verify that proc captured output in memory
	if lo, ok := proc.(interface{ LastOutput() string }); ok {
		if !strings.Contains(lo.LastOutput(), "starting-web-server") {
			t.Fatalf("expected LastOutput to contain process output, got %q", lo.LastOutput())
		}
	}

	// Verify that NO .log or .octo/logs directory was created in the repo temp directory
	octoDir := filepath.Join(temp, ".octo")
	if _, err := os.Stat(octoDir); !os.IsNotExist(err) {
		t.Fatalf("expected .octo directory NOT to exist in repo, but it exists: %v", err)
	}
	logFileInRepo := filepath.Join(temp, "web.log")
	if _, err := os.Stat(logFileInRepo); !os.IsNotExist(err) {
		t.Fatalf("expected web.log NOT to exist in repo root, but it exists")
	}

	// Verify log file was written in DefaultLogDir instead
	if la, ok := proc.(LogAwareProcess); ok {
		logPath := la.LogPath()
		if !strings.HasPrefix(logPath, filepath.Clean(os.TempDir())) {
			t.Fatalf("expected log file under os.TempDir(), got %s", logPath)
		}
		if _, err := os.Stat(logPath); err != nil {
			t.Fatalf("expected log file to exist at %s: %v", logPath, err)
		}
	}
}

func TestShellAdapterStartSanitizesScopedAndTraversalNames(t *testing.T) {
	temp := t.TempDir()
	logDir := t.TempDir()
	adapter := ShellAdapter{}

	for _, comp := range []string{"@calcom/web", "apps/web", "../../etc/passwd"} {
		step := ExecutionStep{
			ID:        "component.test.start",
			Component: comp,
			Command:   "echo ok",
			WorkDir:   temp,
			Phase:     PhaseStart,
		}
		ctx := withLogDir(withSilentExecution(context.Background(), true), logDir)
		proc, err := adapter.Start(ctx, step, ResolvedEnvironment{})
		if err != nil {
			t.Fatalf("Start(%q) failed: %v", comp, err)
		}
		_ = proc.Wait()

		la, ok := proc.(LogAwareProcess)
		if !ok {
			t.Fatalf("expected LogAwareProcess")
		}
		logPath := la.LogPath()
		if filepath.Dir(logPath) != filepath.Clean(logDir) {
			t.Fatalf("expected logPath %q directly inside %q", logPath, logDir)
		}
		if _, err := os.Stat(logPath); err != nil {
			t.Fatalf("expected log file at %q: %v", logPath, err)
		}
	}
}

func TestWithPipedStreamDefaults(t *testing.T) {
	got := withPipedStreamDefaults([]string{"PATH=/usr/bin"})
	found := false
	for _, entry := range got {
		if entry == "PYTHONUNBUFFERED=1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected PYTHONUNBUFFERED=1 to be added, got %v", got)
	}

	preserved := withPipedStreamDefaults([]string{"PATH=/usr/bin", "PYTHONUNBUFFERED=0"})
	count := 0
	for _, entry := range preserved {
		if strings.HasPrefix(entry, "PYTHONUNBUFFERED=") {
			count++
			if entry != "PYTHONUNBUFFERED=0" {
				t.Fatalf("expected existing PYTHONUNBUFFERED=0 to be preserved, got %q", entry)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected single PYTHONUNBUFFERED entry, got %v", preserved)
	}
}

func TestShellAdapterStartUnbuffersPythonOutput(t *testing.T) {
	py := ""
	for _, candidate := range []string{"python3", "python"} {
		if exec.Command(candidate, "--version").Run() == nil {
			py = candidate
			break
		}
	}
	if py == "" {
		t.Skip("python interpreter not installed")
	}

	temp := t.TempDir()
	logDir := t.TempDir()
	scriptPath := filepath.Join(temp, "app.py")
	if err := os.WriteFile(scriptPath, []byte("import time\nprint(' * Running on http://127.0.0.1:5000')\ntime.sleep(30)\n"), 0o644); err != nil {
		t.Fatalf("failed to write test python script: %v", err)
	}
	adapter := ShellAdapter{}
	step := ExecutionStep{
		ID:          "component.flask-demo.start",
		Component:   "flask-demo",
		Command:     py + " app.py",
		WorkDir:     temp,
		Phase:       PhaseStart,
		LongRunning: true,
	}

	ctx := withLogDir(withSilentExecution(context.Background(), true), logDir)
	proc, err := adapter.Start(ctx, step, ResolvedEnvironment{})
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		_ = proc.Stop()
		_ = proc.Wait()
	}()

	op, ok := proc.(interface{ Output() string })
	if !ok {
		t.Fatal("expected Output() method on shellProcess")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(op.Output(), "Running on http://127.0.0.1:5000") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("expected unbuffered python stdout while process is still alive, got %q", op.Output())
}

func TestShellAdapterExecuteCancelsProcessGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix process-group sleep test")
	}
	ctx, cancel := context.WithTimeout(withSilentExecution(context.Background(), true), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := (ShellAdapter{}).Execute(ctx, ExecutionStep{
		ID:      "install.slow",
		Phase:   PhaseInstall,
		Command: "sleep 30 & wait",
	}, ResolvedEnvironment{})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected canceled shell execution to return an error")
	}
	if elapsed > 4*time.Second {
		t.Fatalf("expected Execute to terminate process group promptly on context cancel, took %s", elapsed)
	}
}
