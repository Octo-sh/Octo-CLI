#!/usr/bin/env bash
# ==============================================================================
# Octo Pre-Launch Real-Repo End-to-End Test Suite
# Validates intelligence, planning, preview, topology, env, MCP, and live
# execution/verification/teardown against real repositories.
# ==============================================================================

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
TESTING_DIR="${OCTO_TESTING_DIR:-/Users/harshul/Projects/Octo-testing}"
OSS_CACHE_DIR="${OCTO_BENCH_CACHE:-/tmp/octo-oss-bench}"
RUN_FULL="${OCTO_REAL_TEST_FULL:-0}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --full)
      RUN_FULL=1
      shift
      ;;
    --testing-dir)
      TESTING_DIR="$2"
      shift 2
      ;;
    --oss-cache)
      OSS_CACHE_DIR="$2"
      shift 2
      ;;
    -h|--help)
      echo "Usage: $0 [--full] [--testing-dir PATH] [--oss-cache PATH]"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

# Locate or build a sandbox-safe (CGO_ENABLED=0) octo binary
if [ -n "${OCTO_BIN:-}" ]; then
  OCTO="$OCTO_BIN"
else
  OCTO="/tmp/octo-real-test-bin"
  echo "Building octo binary (CGO_ENABLED=0) -> $OCTO..."
  (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$OCTO" ./cmd/octo) || exit 1
fi

GREEN="\033[0;32m"
BLUE="\033[0;34m"
YELLOW="\033[1;33m"
RED="\033[0;31m"
CYAN="\033[0;36m"
BOLD="\033[1m"
RESET="\033[0m"

echo -e "\n${BOLD}${BLUE}🐙 Octo Pre-Launch Real-Repo Test Suite${RESET}"
echo -e "══════════════════════════════════════════════════════════════════════════════"
echo -e "Octo Binary:      ${CYAN}${OCTO}${RESET}"
echo -e "Local Real Repos: ${CYAN}${TESTING_DIR}${RESET}"
echo -e "OSS Cache Repos:  ${CYAN}${OSS_CACHE_DIR}${RESET}"
echo -e "Full Mode (Rust): ${CYAN}${RUN_FULL}${RESET}"
echo -e "──────────────────────────────────────────────────────────────────────────────\n"

# Delegate structured checks, assertions, MCP tests, and live execution tests to Python
# so JSON parsing, process cleanup, and assertion reporting are rock-solid.
python3 - "$OCTO" "$REPO_ROOT" "$TESTING_DIR" "$OSS_CACHE_DIR" "$RUN_FULL" <<'PYEOF'
import json
import os
import shutil
import signal
import subprocess
import sys
import time

octo_bin = sys.argv[1]
repo_root = sys.argv[2]
testing_dir = sys.argv[3]
oss_cache_dir = sys.argv[4]
run_full = sys.argv[5] == "1"

passed = 0
failed = 0
skipped = 0
failures = []


def record_pass(name, detail=""):
    global passed
    passed += 1
    suffix = f" ({detail})" if detail else ""
    print(f"  \033[0;32m✓ PASS\033[0m  {name}{suffix}")


def record_fail(name, detail):
    global failed
    failed += 1
    failures.append((name, detail))
    print(f"  \033[0;31m✗ FAIL\033[0m  {name}: {detail}")


def record_skip(name, reason):
    global skipped
    skipped += 1
    print(f"  \033[1;33m- SKIP\033[0m  {name}: {reason}")


def run_cmd(args, timeout=30, cwd=None, stdin_data=None):
    return subprocess.run(
        args,
        cwd=cwd,
        input=stdin_data,
        capture_output=True,
        text=True,
        timeout=timeout,
    )


def run_octo_json(subcmd_args, target_dir, timeout=30):
    proc = run_cmd([octo_bin] + subcmd_args + [target_dir], timeout=timeout)
    if proc.returncode != 0:
        err = (proc.stderr or proc.stdout).strip()
        return None, f"exit {proc.returncode}: {err[:240]}"
    try:
        return json.loads(proc.stdout), None
    except Exception as exc:
        return None, f"invalid JSON ({exc}): {proc.stdout[:200]}"


def check_repo_pipeline(label, repo_dir, extra_plan_args=None, check_fn=None):
    extra_plan_args = extra_plan_args or []

    # 1. inspect --json
    inspect_data, err = run_octo_json(["inspect", "--json"], repo_dir)
    if err:
        record_fail(f"{label} :: inspect", err)
        return
    if not inspect_data.get("name") or not inspect_data.get("language") or len(inspect_data.get("components", [])) == 0:
        record_fail(f"{label} :: inspect", f"incomplete model: name={inspect_data.get('name')} lang={inspect_data.get('language')} comps={len(inspect_data.get('components', []))}")
        return
    if check_fn:
        msg = check_fn(inspect_data)
        if msg:
            record_fail(f"{label} :: assertions", msg)
            return

    # 2. plan --json
    plan_data, err = run_octo_json(["plan", "--json"] + extra_plan_args, repo_dir)
    if err:
        record_fail(f"{label} :: plan", err)
        return
    steps = plan_data.get("steps", [])
    if len(steps) == 0:
        record_fail(f"{label} :: plan", "0 plan steps generated")
        return

    # 3. preview --json (and run --dry-run)
    preview_data, err = run_octo_json(["preview", "--json"] + extra_plan_args, repo_dir)
    if err:
        record_fail(f"{label} :: preview", err)
        return
    if "runtime_check" not in preview_data:
        record_fail(f"{label} :: preview", "missing runtime_check in preview JSON")
        return

    dry_proc = run_cmd([octo_bin, "run", "--dry-run"] + extra_plan_args + [repo_dir], timeout=30)
    if dry_proc.returncode != 0:
        record_fail(f"{label} :: run --dry-run", (dry_proc.stderr or dry_proc.stdout).strip()[:200])
        return

    # 4. graph --json & env --json
    graph_data, err = run_octo_json(["graph", "--json"], repo_dir)
    if err or "nodes" not in graph_data:
        record_fail(f"{label} :: graph", err or "missing nodes")
        return

    env_data, err = run_octo_json(["env", "--json"], repo_dir)
    if err or "total_variables" not in env_data:
        record_fail(f"{label} :: env", err or "missing total_variables")
        return

    # 5. verify --json (plan + lock check; expected to fail only when an active port check requires running process)
    verify_proc = run_cmd([octo_bin, "verify", "--json"] + extra_plan_args + [repo_dir], timeout=30)
    try:
        verify_json = json.loads(verify_proc.stdout) if verify_proc.stdout.strip() else {}
    except Exception:
        verify_json = {}
    if not verify_json or "checks" not in verify_json:
        record_fail(f"{label} :: verify", f"missing/invalid verify JSON (rc={verify_proc.returncode}): {(verify_proc.stderr or verify_proc.stdout)[:200]}")
        return

    record_pass(
        label,
        f"lang={inspect_data.get('language')}, comps={len(inspect_data.get('components', []))}, svcs={len(inspect_data.get('services', []))}, steps={len(steps)}",
    )


def comp_by_name(inspect_data, name):
    for c in inspect_data.get("components", []):
        if c.get("name") == name:
            return c
    return None


def assert_fastapi_realworld(d):
    if d.get("language") != "Python" or d.get("framework") != "FastAPI" or d.get("package_manager") != "poetry":
        return f"unexpected stack: {d.get('language')}/{d.get('framework')}/{d.get('package_manager')}"
    if len(d.get("services", [])) < 2:
        return f"expected >=2 compose services, got {len(d.get('services', []))}"


def assert_gum(d):
    if d.get("name") != "gum" or d.get("language") != "Go":
        return f"unexpected name/lang: {d.get('name')}/{d.get('language')}"
    if not comp_by_name(d, "gum"):
        return "expected component named 'gum' (not 'v2')"


def assert_headlamp(d):
    app = comp_by_name(d, "app")
    if not app or app.get("framework") == "Next.js":
        return f"app misclassified: {app}"
    backend = comp_by_name(d, "backend")
    if not backend or backend.get("role") != "application" or backend.get("run_command") != "go run ./cmd":
        return f"backend misclassified: {backend}"
    frontend = comp_by_name(d, "frontend")
    if not frontend or frontend.get("role") != "application":
        return f"frontend misclassified: {frontend}"


def assert_nextjs_boilerplate(d):
    if d.get("language") != "Node" or d.get("framework") != "Next.js":
        return f"unexpected stack: {d.get('language')}/{d.get('framework')}"


def assert_node_express(d):
    if d.get("language") != "Node" or d.get("framework") != "Express":
        return f"unexpected stack: {d.get('language')}/{d.get('framework')}"


def assert_xh(d):
    if d.get("language") != "Rust" or d.get("package_manager") != "cargo":
        return f"unexpected stack: {d.get('language')}/{d.get('package_manager')}"


def assert_excalidraw(d):
    app = comp_by_name(d, "excalidraw-app")
    if not app or app.get("package_manager") != "pnpm" or "pnpm" not in (app.get("run_command") or ""):
        return f"excalidraw-app should inherit pnpm: {app}"


def assert_fullstack_fastapi(d):
    app = comp_by_name(d, "app")
    fe = comp_by_name(d, "frontend")
    if not app or app.get("package_manager") != "uv" or "uv run" not in (app.get("run_command") or ""):
        return f"backend app should inherit uv: {app}"
    if not fe or fe.get("package_manager") != "bun" or "bun" not in (fe.get("run_command") or ""):
        return f"frontend should inherit bun: {fe}"


# ==============================================================================
# STAGE 1: Real-Repo Static Intelligence, Planning, Preview, Graph, Env, Verify
# ==============================================================================
print("\033[1mStage 1: Real-Repo Intelligence, Planning, Preview, Graph, Env & Verify\033[0m")

local_repos = [
    ("fastapi-realworld", [], assert_fastapi_realworld),
    ("go-gin-examples", ["--only", "component:example1"], None),
    ("gum", [], assert_gum),
    ("headlamp", [], assert_headlamp),
    ("nextjs-boilerplate", [], assert_nextjs_boilerplate),
    ("node-express-realworld", [], assert_node_express),
    ("xh", [], assert_xh),
]

for name, extra_args, check_fn in local_repos:
    path = os.path.join(testing_dir, name)
    if os.path.isdir(path):
        check_repo_pipeline(f"local/{name}", path, extra_args, check_fn)
    else:
        record_skip(f"local/{name}", f"not found at {path}")

oss_repos = [
    ("pocketbase/pocketbase", [], None),
    ("fastapi/full-stack-fastapi-template", [], assert_fullstack_fastapi),
    ("excalidraw/excalidraw", [], assert_excalidraw),
    ("headlamp-k8s/headlamp", [], assert_headlamp),
]

for slug, extra_args, check_fn in oss_repos:
    path = os.path.join(oss_cache_dir, slug)
    if os.path.isdir(os.path.join(path, ".git")):
        check_repo_pipeline(f"oss/{slug}", path, extra_args, check_fn)
    else:
        record_skip(f"oss/{slug}", f"not cloned in {path}")


# ==============================================================================
# STAGE 2: Real-Repo MCP Protocol Verification
# ==============================================================================
print("\n\033[1mStage 2: Model Context Protocol (MCP) over stdio\033[0m")

mcp_target = os.path.join(testing_dir, "headlamp")
if not os.path.isdir(mcp_target):
    mcp_target = os.path.join(repo_root, "test", "fixtures", "smoke-app")

mcp_requests = [
    {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2024-11-05", "capabilities": {}, "clientInfo": {"name": "real-repo-test", "version": "1.0"}}},
    {"jsonrpc": "2.0", "method": "notifications/initialized"},
    {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}},
    {"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "octo_inspect", "arguments": {"path": mcp_target}}},
    {"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": {"name": "octo_diagnose", "arguments": {"path": mcp_target}}},
    {"jsonrpc": "2.0", "id": 5, "method": "resources/read", "params": {"uri": f"octo://topology?path={mcp_target}"}},
    {"jsonrpc": "2.0", "id": 6, "method": "resources/read", "params": {"uri": f"octo://execution-plan?path={mcp_target}"}},
    {"jsonrpc": "2.0", "id": 7, "method": "resources/read", "params": {"uri": f"octo://env?path={mcp_target}"}},
]

mcp_input = "\n".join(json.dumps(r) for r in mcp_requests) + "\n"
mcp_proc = run_cmd([octo_bin, "mcp"], stdin_data=mcp_input, timeout=30)
if mcp_proc.returncode != 0:
    record_fail("mcp :: stdio session", f"rc={mcp_proc.returncode}: {mcp_proc.stderr[:200]}")
else:
    responses = {}
    for line in mcp_proc.stdout.strip().splitlines():
        try:
            msg = json.loads(line)
            if "id" in msg:
                responses[msg["id"]] = msg
        except Exception:
            pass
    tools = [t["name"] for t in responses.get(2, {}).get("result", {}).get("tools", [])]
    if tools != ["octo_inspect", "octo_run_and_verify", "octo_diagnose"]:
        record_fail("mcp :: tools/list", f"expected 3 v2 tools, got {tools}")
    else:
        record_pass("mcp :: tools/list", f"{len(tools)} tools registered")

    for req_id, label in [(3, "octo_inspect"), (4, "octo_diagnose")]:
        resp = responses.get(req_id, {})
        res = resp.get("result", {})
        if resp.get("error") or res.get("isError"):
            record_fail(f"mcp :: {label}", str(resp)[:220])
        else:
            text = res.get("content", [{}])[0].get("text", "")
            if not text:
                record_fail(f"mcp :: {label}", "empty response text")
            else:
                record_pass(f"mcp :: {label}", f"{len(text)} bytes")

    for req_id, label in [(5, "octo://topology"), (6, "octo://execution-plan"), (7, "octo://env")]:
        resp = responses.get(req_id, {})
        res = resp.get("result", {})
        contents = res.get("contents", [])
        if resp.get("error") or not contents or not contents[0].get("text"):
            record_fail(f"mcp :: {label}", str(resp)[:220])
        else:
            record_pass(f"mcp :: {label}", f"{len(contents[0]['text'])} bytes")


# ==============================================================================
# STAGE 3: Live Execution, Port Readiness, .octo.lock & Clean Teardown
# ==============================================================================
print("\n\033[1mStage 3: Live Execution, Verification, Lock Persistence & Teardown\033[0m")

def snapshot_octo_artifacts(repo_dir):
    return {
        "lock": os.path.exists(os.path.join(repo_dir, ".octo.lock")),
        "octo_dir": os.path.exists(os.path.join(repo_dir, ".octo")),
    }


def cleanup_octo_artifacts(repo_dir, snap):
    proc_file = os.path.join(repo_dir, ".octo", "processes.json")
    if os.path.exists(proc_file):
        try:
            with open(proc_file) as f:
                procs = json.load(f)
            for p in procs:
                pid = p.get("pid")
                if pid:
                    try:
                        os.killpg(os.getpgid(pid), signal.SIGTERM)
                    except Exception:
                        try:
                            os.kill(pid, signal.SIGTERM)
                        except Exception:
                            pass
                    time.sleep(0.2)
                    try:
                        os.kill(pid, signal.SIGKILL)
                    except Exception:
                        pass
        except Exception:
            pass
    if not snap["lock"]:
        lock_path = os.path.join(repo_dir, ".octo.lock")
        if os.path.exists(lock_path):
            os.remove(lock_path)
    if not snap["octo_dir"]:
        octo_dir = os.path.join(repo_dir, ".octo")
        if os.path.isdir(octo_dir):
            shutil.rmtree(octo_dir, ignore_errors=True)


# 3a. Built-in Node smoke-app fixture
smoke_dir = os.path.join(repo_root, "test", "fixtures", "smoke-app")
smoke_snap = snapshot_octo_artifacts(smoke_dir)
had_smoke_lock = os.path.exists(os.path.join(smoke_dir, "package-lock.json"))
try:
    p_run = run_cmd([octo_bin, "run", "-T", "--skip-env", "--json", smoke_dir], timeout=30)
    if p_run.returncode != 0:
        record_fail("live/smoke-app :: octo run", (p_run.stderr or p_run.stdout)[:240])
    else:
        rep = json.loads(p_run.stdout)
        if not rep.get("success") or not rep.get("verified_startup"):
            record_fail("live/smoke-app :: octo run", f"success={rep.get('success')} verified={rep.get('verified_startup')} reason={rep.get('failure_reason')}")
        else:
            p_ver = run_cmd([octo_bin, "verify", "--strict", "--json", smoke_dir], timeout=20)
            vjson = json.loads(p_ver.stdout) if p_ver.stdout.strip() else {}
            if p_ver.returncode != 0 or not vjson.get("success") or not vjson.get("lock_present"):
                record_fail("live/smoke-app :: octo verify --strict", f"rc={p_ver.returncode} out={p_ver.stdout[:200]}")
            else:
                record_pass("live/smoke-app (Node CLI)", "run + .octo.lock + strict verify")
finally:
    cleanup_octo_artifacts(smoke_dir, smoke_snap)
    if not had_smoke_lock:
        pkg_lock = os.path.join(smoke_dir, "package-lock.json")
        if os.path.exists(pkg_lock):
            os.remove(pkg_lock)

# 3b. Real Go CLI: gum
gum_dir = os.path.join(testing_dir, "gum")
if os.path.isdir(gum_dir) and shutil.which("go"):
    gum_snap = snapshot_octo_artifacts(gum_dir)
    try:
        p_run = run_cmd([octo_bin, "run", "-T", "--skip-env", "--json", gum_dir, "--", "--version"], timeout=90)
        if p_run.returncode != 0:
            record_fail("live/gum :: octo run", (p_run.stderr or p_run.stdout)[:240])
        else:
            rep = json.loads(p_run.stdout)
            if not rep.get("success") or not rep.get("verified_startup"):
                record_fail("live/gum :: octo run", f"reason={rep.get('failure_reason')}")
            else:
                p_ver = run_cmd([octo_bin, "verify", "--strict", "--json", gum_dir], timeout=20)
                if p_ver.returncode != 0:
                    record_fail("live/gum :: verify --strict", (p_ver.stderr or p_ver.stdout)[:200])
                else:
                    record_pass("live/gum (Go CLI)", "compile + run + .octo.lock + strict verify")
    finally:
        cleanup_octo_artifacts(gum_dir, gum_snap)
else:
    record_skip("live/gum (Go CLI)", "gum repo or go binary missing")

# 3c. Real Go HTTP Server: go-gin-examples (--only component:example1, detached + live port verify + teardown)
gin_dir = os.path.join(testing_dir, "go-gin-examples")
if os.path.isdir(gin_dir) and shutil.which("go"):
    gin_snap = snapshot_octo_artifacts(gin_dir)
    try:
        p_run = run_cmd([octo_bin, "run", "-T", "-d", "--skip-env", "--only", "component:example1", "--json", gin_dir], timeout=90)
        if p_run.returncode != 0:
            record_fail("live/go-gin-examples :: octo run -d", (p_run.stderr or p_run.stdout)[:240])
        else:
            rep = json.loads(p_run.stdout)
            procs = rep.get("active_processes", [])
            if not rep.get("success") or not rep.get("verified_startup") or len(procs) == 0 or not procs[0].get("verified"):
                record_fail("live/go-gin-examples :: octo run -d", f"rep={rep}")
            else:
                p_ver = run_cmd([octo_bin, "verify", "--strict", "--only", "component:example1", "--json", gin_dir], timeout=20)
                vjson = json.loads(p_ver.stdout) if p_ver.stdout.strip() else {}
                if p_ver.returncode != 0 or not vjson.get("success"):
                    record_fail("live/go-gin-examples :: verify --strict", f"rc={p_ver.returncode} out={p_ver.stdout[:200]}")
                else:
                    record_pass("live/go-gin-examples (Go Gin HTTP :8080)", f"pid={procs[0].get('pid')}, live port verified + strict verify + teardown")
    finally:
        cleanup_octo_artifacts(gin_dir, gin_snap)
else:
    record_skip("live/go-gin-examples (Go Gin HTTP)", "go-gin-examples repo or go binary missing")

# 3d. Optional Real Rust CLI: xh (only in --full mode due to ~885MB target dir)
xh_dir = os.path.join(testing_dir, "xh")
if run_full and os.path.isdir(xh_dir) and shutil.which("cargo"):
    xh_snap = snapshot_octo_artifacts(xh_dir)
    had_target = os.path.isdir(os.path.join(xh_dir, "target"))
    try:
        p_run = run_cmd([octo_bin, "run", "-T", "--skip-env", "--json", xh_dir, "--", "--version"], timeout=180)
        if p_run.returncode != 0:
            record_fail("live/xh :: octo run", (p_run.stderr or p_run.stdout)[:240])
        else:
            rep = json.loads(p_run.stdout)
            if rep.get("success") and rep.get("verified_startup"):
                record_pass("live/xh (Rust CLI)", "cargo fetch + build + run verified")
            else:
                record_fail("live/xh :: octo run", f"reason={rep.get('failure_reason')}")
    finally:
        cleanup_octo_artifacts(xh_dir, xh_snap)
        if not had_target:
            shutil.rmtree(os.path.join(xh_dir, "target"), ignore_errors=True)
else:
    record_skip("live/xh (Rust CLI)", "pass --full to include Rust cargo build/run")


# ==============================================================================
# STAGE 4: Built-in Canonical Benchmark Suite (8 Archetypes)
# ==============================================================================
print("\n\033[1mStage 4: Canonical Benchmark Suite (octo benchmark --suite)\033[0m")
p_bench = run_cmd([octo_bin, "benchmark", "--suite", "--json"], timeout=120)
if p_bench.returncode != 0:
    record_fail("benchmark --suite", (p_bench.stderr or p_bench.stdout)[:240])
else:
    try:
        bench = json.loads(p_bench.stdout)
        rate = bench.get("octo_pass_rate", 0)
        total = bench.get("total_cases", 0)
        if rate == 100.0 and total > 0:
            record_pass("benchmark --suite", f"{total}/{total} archetypes Pass@1 = {rate}%")
        else:
            failed_cases = [r.get("archetype") for r in bench.get("results", []) if not r.get("octo_score", {}).get("one_shot_success")]
            record_fail("benchmark --suite", f"pass_rate={rate}% failed={failed_cases}")
    except Exception as exc:
        record_fail("benchmark --suite", f"invalid JSON ({exc})")


# ==============================================================================
# Summary
# ==============================================================================
print("\n──────────────────────────────────────────────────────────────────────────────")
print(f"Summary: \033[0;32m{passed} passed\033[0m, \033[0;31m{failed} failed\033[0m, \033[1;33m{skipped} skipped\033[0m")
if failures:
    print("\nFailures:")
    for name, detail in failures:
        print(f"  - {name}: {detail}")
    sys.exit(1)
sys.exit(0)
PYEOF
