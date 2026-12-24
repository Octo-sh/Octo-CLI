//go:build darwin

package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDiagFlaskIntelTiming(t *testing.T) {
	var out strings.Builder

	py3Path, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 not found: %v", err)
	}
	verOut, err := exec.Command(py3Path, "--version").CombinedOutput()
	out.WriteString(fmt.Sprintf("python3_path=%s\npython3_version=%s (err=%v)\n", py3Path, strings.TrimSpace(string(verOut)), err))

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "octo")
	tBuild := time.Now()
	if bOut, bErr := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); bErr != nil {
		t.Fatalf("go build failed: %v\n%s", bErr, string(bOut))
	}
	out.WriteString(fmt.Sprintf("go_build_s=%.2f\n", time.Since(tBuild).Seconds()))

	demo := filepath.Join(tmp, "flask-demo")
	if err := os.MkdirAll(demo, 0o755); err != nil {
		t.Fatalf("mkdir demo: %v", err)
	}
	appPy := "from flask import Flask\napp = Flask(__name__)\n\n@app.route(\"/\")\ndef hello():\n    return \"Hello from macOS\"\n"
	if err := os.WriteFile(filepath.Join(demo, "app.py"), []byte(appPy), 0o644); err != nil {
		t.Fatalf("write app.py: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demo, "requirements.txt"), []byte("flask\n"), 0o644); err != nil {
		t.Fatalf("write requirements.txt: %v", err)
	}

	venvDir := filepath.Join(demo, ".venv")
	tVenv := time.Now()
	if vOut, vErr := exec.Command(py3Path, "-m", "venv", venvDir).CombinedOutput(); vErr != nil {
		t.Fatalf("venv create failed: %v\n%s", vErr, string(vOut))
	}
	out.WriteString(fmt.Sprintf("venv_create_s=%.2f\n", time.Since(tVenv).Seconds()))

	venvPy := filepath.Join(venvDir, "bin", "python")
	tPip := time.Now()
	if pOut, pErr := exec.Command(venvPy, "-m", "pip", "install", "--quiet", "flask").CombinedOutput(); pErr != nil {
		t.Fatalf("pip install failed: %v\n%s", pErr, string(pOut))
	}
	out.WriteString(fmt.Sprintf("pip_install_flask_s=%.2f\n", time.Since(tPip).Seconds()))

	for i := 1; i <= 2; i++ {
		tImp := time.Now()
		iOut, iErr := exec.Command(venvPy, "-c", "import flask").CombinedOutput()
		out.WriteString(fmt.Sprintf("import_flask_run%d_s=%.3f (err=%v out=%q)\n", i, time.Since(tImp).Seconds(), iErr, strings.TrimSpace(string(iOut))))
	}

	tNoop := time.Now()
	_, nErr := exec.Command(venvPy, "-m", "pip", "install", "-r", filepath.Join(demo, "requirements.txt")).CombinedOutput()
	out.WriteString(fmt.Sprintf("pip_noop_check_s=%.2f (err=%v)\n", time.Since(tNoop).Seconds(), nErr))

	logPath := filepath.Join(tmp, "octo.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create log file: %v", err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(bin, "run", demo, "--no-tui")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	tOcto := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start octo: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	client := &http.Client{Timeout: 500 * time.Millisecond}
	lockPath := filepath.Join(demo, ".octo.lock")
	servedAt := time.Duration(-1)
	lockAt := time.Duration(-1)

	deadline := time.After(45 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-deadline:
			break loop
		case err := <-waitDone:
			out.WriteString(fmt.Sprintf("octo_exited_early_s=%.2f err=%v\n", time.Since(tOcto).Seconds(), err))
			break loop
		case <-ticker.C:
			if servedAt < 0 {
				if resp, gErr := client.Get("http://127.0.0.1:5000/"); gErr == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusOK {
						servedAt = time.Since(tOcto)
					}
				}
			}
			if lockAt < 0 {
				if _, sErr := os.Stat(lockPath); sErr == nil {
					lockAt = time.Since(tOcto)
				}
			}
			if servedAt >= 0 && lockAt >= 0 {
				break loop
			}
		}
	}

	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	select {
	case <-waitDone:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-waitDone
	}

	if servedAt >= 0 {
		out.WriteString(fmt.Sprintf("octo_prewarmed_served_200_s=%.2f\n", servedAt.Seconds()))
	} else {
		out.WriteString("octo_prewarmed_served_200_s=NEVER\n")
	}
	if lockAt >= 0 {
		out.WriteString(fmt.Sprintf("octo_prewarmed_lock_confirmed_s=%.2f\n", lockAt.Seconds()))
	} else {
		out.WriteString("octo_prewarmed_lock_confirmed_s=NEVER\n")
	}

	logBytes, _ := os.ReadFile(logPath)
	out.WriteString("=== octo.log ===\n")
	out.Write(logBytes)

	t.Fatalf("DIAG_TIMINGS\n%s", out.String())
}
