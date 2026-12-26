# Real-Agent A/B Test Harness

Zero-dependency Python 3 harness for comparing a **real AI coding agent** on pinned open-source repositories **without** vs. **with** Octo MCP. Run on-demand or before a release (not on every PR).

## Quickstart

### 1. Compare two saved Antigravity transcripts immediately
```bash
python3 scripts/agent_ab/ab_harness.py parse \
  /path/to/without-octo/transcript.jsonl \
  /path/to/with-octo/transcript.jsonl \
  --repo expense-tracker-mern
```

Add `--format json --out result.json` for machine-readable output.

### 2. Preview a corpus run (zero tokens, zero network)
```bash
python3 scripts/agent_ab/ab_harness.py run --dry-run
```

### 3. Run a live A/B comparison
```bash
python3 scripts/agent_ab/ab_harness.py run \
  --agent agy \
  --repo expense-tracker-mern \
  --out /tmp/ab-expense-tracker.json
```

Supported `--agent` values: `agy` (Antigravity CLI) and `claude` (Claude Code CLI). Disable Octo MCP in your global agent config for Run A (`without-octo`) and enable it for Run B (`with-octo`) so the comparison stays fair.

## Fair A/B Rules
- Use pinned commit SHAs from `corpus.json` so results remain comparable across releases.
- Run both sides from fresh temporary checkouts with the same model and prompt.
- Use `occupy_port` fixtures (e.g. port `3000` for `expense-tracker-mern`) to test busy-port fallback deterministically.
- Always verify startup with an independent TCP/HTTP probe (`probe_http`) rather than trusting the agent's own summary.

## Unit Tests
```bash
python3 -m unittest discover -s scripts/agent_ab -v
```
