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

func TestDiagFlaskDNSSplit(t *testing.T) {
	var out strings.Builder

	py3Path, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3 not found: %v", err)
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "octo")
	if bOut, bErr := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); bErr != nil {
		t.Fatalf("go build failed: %v\n%s", bErr, string(bOut))
	}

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
	if vOut, vErr := exec.Command(py3Path, "-m", "venv", venvDir).CombinedOutput(); vErr != nil {
		t.Fatalf("venv create failed: %v\n%s", vErr, string(vOut))
	}
	venvPy := filepath.Join(venvDir, "bin", "python")
	if pOut, pErr := exec.Command(venvPy, "-m", "pip", "install", "--quiet", "flask").CombinedOutput(); pErr != nil {
		t.Fatalf("pip install failed: %v\n%s", pErr, string(pOut))
	}

	// 1. octo plan alone against pre-built venv
	tPlan := time.Now()
	planOut, planErr := exec.Command(bin, "plan", demo).CombinedOutput()
	out.WriteString(fmt.Sprintf("octo_plan_s=%.3f (err=%v len=%d)\n", time.Since(tPlan).Seconds(), planErr, len(planOut)))

	// 2. bare flask run to first HTTP 200
	logPath := filepath.Join(tmp, "flask_direct.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create flask log: %v", err)
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(venvPy, "-m", "flask", "run")
	cmd.Dir = demo
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	tFlask := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start flask: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	client := &http.Client{Timeout: 500 * time.Millisecond}
	servedAt := time.Duration(-1)
	deadline := time.After(45 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-deadline:
			break loop
		case err := <-waitDone:
			out.WriteString(fmt.Sprintf("flask_exited_early_s=%.2f err=%v\n", time.Since(tFlask).Seconds(), err))
			break loop
		case <-ticker.C:
			if resp, gErr := client.Get("http://127.0.0.1:5000/"); gErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					servedAt = time.Since(tFlask)
					break loop
				}
			}
		}
	}

	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	select {
	case <-waitDone:
	case <-time.After(5 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-waitDone
	}
	if servedAt >= 0 {
		out.WriteString(fmt.Sprintf("bare_flask_run_served_200_s=%.2f\n", servedAt.Seconds()))
	} else {
		out.WriteString("bare_flask_run_served_200_s=NEVER\n")
	}

	// 3. socket.getfqdn()
	tFQDN := time.Now()
	fqdnOut, fqdnErr := exec.Command(venvPy, "-c", "import socket; print(socket.getfqdn())").CombinedOutput()
	out.WriteString(fmt.Sprintf("getfqdn_s=%.3f (err=%v out=%q)\n", time.Since(tFQDN).Seconds(), fqdnErr, strings.TrimSpace(string(fqdnOut))))

	// 4. getent hosts $(hostname) + macOS equivalents
	hnOut, hnErr := exec.Command("hostname").CombinedOutput()
	hostname := strings.TrimSpace(string(hnOut))
	out.WriteString(fmt.Sprintf("hostname=%q (err=%v)\n", hostname, hnErr))

	tGetent := time.Now()
	getentOut, getentErr := exec.Command("sh", "-c", "getent hosts \"$(hostname)\"").CombinedOutput()
	out.WriteString(fmt.Sprintf("getent_hosts_s=%.3f (err=%v out=%q)\n", time.Since(tGetent).Seconds(), getentErr, strings.TrimSpace(string(getentOut))))

	tDS := time.Now()
	dsOut, dsErr := exec.Command("dscacheutil", "-q", "host", "-a", "name", hostname).CombinedOutput()
	out.WriteString(fmt.Sprintf("dscacheutil_s=%.3f (err=%v out=%q)\n", time.Since(tDS).Seconds(), dsErr, strings.TrimSpace(string(dsOut))))

	tGHBN := time.Now()
	ghbnOut, ghbnErr := exec.Command(venvPy, "-c", "import socket; print(socket.gethostbyname(socket.gethostname()))").CombinedOutput()
	out.WriteString(fmt.Sprintf("gethostbyname_s=%.3f (err=%v out=%q)\n", time.Since(tGHBN).Seconds(), ghbnErr, strings.TrimSpace(string(ghbnOut))))

	tRev := time.Now()
	revOut, revErr := exec.Command(venvPy, "-c", "import socket; print(socket.gethostbyaddr('127.0.0.1'))").CombinedOutput()
	out.WriteString(fmt.Sprintf("gethostbyaddr_127_s=%.3f (err=%v out=%q)\n", time.Since(tRev).Seconds(), revErr, strings.TrimSpace(string(revOut))))

	flaskBytes, _ := os.ReadFile(logPath)
	out.WriteString("=== flask_direct.log ===\n")
	out.Write(flaskBytes)

	t.Fatalf("DIAG_DNS_SPLIT\n%s", out.String())
}
