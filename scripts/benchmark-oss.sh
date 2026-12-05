#!/usr/bin/env bash
# ==============================================================================
# Octo Real-World Open Source Benchmark Suite
# Shallow-clones curated top OSS repositories and verifies Octo intelligence
# ==============================================================================

set -uo pipefail

CACHE_DIR="${OCTO_BENCH_CACHE:-/tmp/octo-oss-bench}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

# Locate or build octo binary
if [ -n "${OCTO_BIN:-}" ]; then
  OCTO="$OCTO_BIN"
elif [ -x "$REPO_ROOT/bin/octo" ]; then
  OCTO="$REPO_ROOT/bin/octo"
elif command -v octo >/dev/null 2>&1; then
  OCTO="$(command -v octo)"
else
  echo "Building octo binary..."
  mkdir -p "$REPO_ROOT/bin"
  go build -o "$REPO_ROOT/bin/octo" "$REPO_ROOT/cmd/octo"
  OCTO="$REPO_ROOT/bin/octo"
fi

# Default curated repositories
CURATED_REPOS=(
  "pocketbase/pocketbase"
  "fastapi/full-stack-fastapi-template"
  "excalidraw/excalidraw"
  "headlamp-k8s/headlamp"
  "calcom/cal.com"
)

# Parse CLI options
TARGET_REPOS=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    -r|--repo)
      TARGET_REPOS+=("$2")
      shift 2
      ;;
    -c|--cache)
      CACHE_DIR="$2"
      shift 2
      ;;
    -h|--help)
      echo "Usage: $0 [-r|--repo owner/repo] [-c|--cache path]"
      exit 0
      ;;
    *)
      TARGET_REPOS+=("$1")
      shift
      ;;
  esac
done

if [ ${#TARGET_REPOS[@]} -eq 0 ]; then
  TARGET_REPOS=("${CURATED_REPOS[@]}")
fi

mkdir -p "$CACHE_DIR"

# Formatting colors
GREEN="\033[0;32m"
BLUE="\033[0;34m"
YELLOW="\033[1;33m"
CYAN="\033[0;36m"
BOLD="\033[1m"
RED="\033[0;31m"
RESET="\033[0m"

echo -e "\n${BOLD}${BLUE}🐙 Octo Real-World Open Source Benchmark Suite${RESET}"
echo -e "══════════════════════════════════════════════════════════════════════════════════════"
echo -e "Cache Directory: ${CYAN}${CACHE_DIR}${RESET}"
echo -e "Octo Binary:     ${CYAN}${OCTO}${RESET}"
echo -e "Target Repos:    ${BOLD}${#TARGET_REPOS[@]}${RESET}"
echo -e "──────────────────────────────────────────────────────────────────────────────────────\n"

# Prepare results accumulator
RESULTS_JSON="$CACHE_DIR/results.json"
echo "[]" > "$RESULTS_JSON"

for REPO in "${TARGET_REPOS[@]}"; do
  REPO_NAME=$(basename "$REPO")
  REPO_DIR="$CACHE_DIR/$REPO"

  echo -e "▶ Benchmarking ${BOLD}${CYAN}${REPO}${RESET}..."

  if [ ! -d "$REPO_DIR/.git" ]; then
    echo -e "  Cloning ${REPO} (depth 1)..."
    rm -rf "$REPO_DIR"
    mkdir -p "$(dirname "$REPO_DIR")"
    if ! git clone --depth 1 --single-branch "https://github.com/${REPO}.git" "$REPO_DIR" 2>&1 | sed 's/^/    /'; then
      echo -e "  ${RED}Failed to clone ${REPO}${RESET}"
      continue
    fi
  else
    echo -e "  Using cached clone at ${REPO_DIR}"
  fi

  # Execute evaluation using python harness to ensure microsecond timing & accurate JSON extraction
  python3 - "$OCTO" "$REPO" "$REPO_DIR" "$RESULTS_JSON" <<'EOF'
import json
import os
import subprocess
import sys
import time

octo_bin = sys.argv[1]
repo_slug = sys.argv[2]
repo_dir = sys.argv[3]
results_file = sys.argv[4]

# Measure inspect latency
t0 = time.perf_counter()
inspect_proc = subprocess.run([octo_bin, "inspect", repo_dir, "--json"], capture_output=True, text=True)
inspect_ms = round((time.perf_counter() - t0) * 1000, 1)

inspect_ok = inspect_proc.returncode == 0
inspect_data = {}
if inspect_ok:
    try:
        inspect_data = json.loads(inspect_proc.stdout)
    except Exception:
        inspect_ok = False

# Measure plan latency
t1 = time.perf_counter()
plan_proc = subprocess.run([octo_bin, "plan", repo_dir, "--json"], capture_output=True, text=True)
plan_ms = round((time.perf_counter() - t1) * 1000, 1)

plan_ok = plan_proc.returncode == 0
plan_data = {}
if plan_ok:
    try:
        plan_data = json.loads(plan_proc.stdout)
    except Exception:
        plan_ok = False

# Extract metrics
lang = inspect_data.get("language", "Unknown")
framework = inspect_data.get("framework", "")
pkg_mgr = inspect_data.get("package_manager", "")
stack_parts = [p for p in [lang, framework, pkg_mgr] if p]
stack = " + ".join(stack_parts) if stack_parts else "Unknown"

components = inspect_data.get("components", [])
services = inspect_data.get("services", [])
comp_count = len(components)
svc_count = len(services)
entities_str = f"{comp_count} comps"
if svc_count > 0:
    entities_str += f", {svc_count} svcs"

plan_steps = len(plan_data.get("steps", []))
primary_cmd = ""
for s in plan_data.get("steps", []):
    if s.get("phase") == "start" and s.get("command"):
        primary_cmd = s.get("command")
        break

env_vars = inspect_data.get("environment", {}).get("variables", [])
req_env = sum(1 for v in env_vars if v.get("required", False))

record = {
    "repo": repo_slug,
    "stack": stack,
    "entities": entities_str,
    "inspect_ms": inspect_ms,
    "plan_ms": plan_ms,
    "total_ms": round(inspect_ms + plan_ms, 1),
    "steps": plan_steps,
    "primary_cmd": primary_cmd,
    "inspect_ok": inspect_ok,
    "plan_ok": plan_ok,
    "env_total": len(env_vars),
    "env_required": req_env,
}

with open(results_file, "r") as f:
    existing = json.load(f)
existing.append(record)
with open(results_file, "w") as f:
    json.dump(existing, f, indent=2)

status_str = "PASS" if (inspect_ok and plan_ok) else "FAIL"
print(f"  Result: {status_str} | Stack: {stack} | Entities: {entities_str} | Latency: {inspect_ms}ms (inspect) + {plan_ms}ms (plan) = {round(inspect_ms + plan_ms, 1)}ms | Steps: {plan_steps}")
EOF

  echo ""
done

# Render Summary Table
echo -e "${BOLD}${BLUE}══════════════════════════════════════════════════════════════════════════════════════${RESET}"
echo -e "${BOLD}📊 REAL-WORLD OPEN SOURCE BENCHMARK MATRIX${RESET}"
echo -e "${BOLD}${BLUE}══════════════════════════════════════════════════════════════════════════════════════${RESET}"

python3 - "$RESULTS_JSON" <<'EOF'
import json
import sys

results_file = sys.argv[1]
with open(results_file) as f:
    results = json.load(f)

header = f"{'REPOSITORY':<36} | {'STACK':<25} | {'ENTITIES':<18} | {'INSPECT':<8} | {'PLAN':<8} | {'STEPS':<5} | {'STATUS'}"
print(header)
print("-" * len(header))

for r in results:
    status = "✅ PASS" if (r["inspect_ok"] and r["plan_ok"]) else "❌ FAIL"
    print(f"{r['repo']:<36} | {r['stack']:<25} | {r['entities']:<18} | {r['inspect_ms']:>6.1f}ms | {r['plan_ms']:>6.1f}ms | {r['steps']:>5} | {status}")

print("\n" + "=" * len(header) + "\n")

print("### Markdown Table for docs/BENCHMARK.md:\n")
print("| Repository | Architecture / Stack | Discovered Entities | Inspect Latency | Plan Latency | Plan Steps | Deterministic Plan Status |")
print("| :--- | :--- | :--- | :---: | :---: | :---: | :---: |")
for r in results:
    status = "Pass@1 (100%)" if (r["inspect_ok"] and r["plan_ok"]) else "Fail"
    repo_name = r["repo"]
    print(f"| [`{repo_name}`](https://github.com/{repo_name}) | {r['stack']} | {r['entities']} | {r['inspect_ms']:.1f} ms | {r['plan_ms']:.1f} ms | {r['steps']} steps | **{status}** |")

EOF
