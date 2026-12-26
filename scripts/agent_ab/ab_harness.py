#!/usr/bin/env python3
"""Real-agent A/B test harness for Octo (without vs. with Octo MCP).

Zero external dependencies (Python 3 stdlib only).

Subcommands:
  parse <without_transcript.jsonl> <with_transcript.jsonl> [--format markdown|json] [--out FILE]
      Parse two saved Antigravity transcript.jsonl files and print an exact A/B scorecard.

  run --corpus scripts/agent_ab/corpus.json [--repo NAME] [--agent agy|claude] [--dry-run] [--out FILE]
      Prepare isolated fresh checkouts at pinned SHAs, optionally occupy a conflicting port,
      invoke the headless agent CLI for Run A (without Octo) and Run B (with Octo), run an
      independent TCP/HTTP probe, check cleanup, and emit a comparison report.
"""

from __future__ import annotations

import argparse
import json
import os
import pathlib
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from contextlib import contextmanager
from datetime import datetime
from typing import Any, Iterator


def _parse_iso(ts: str | None) -> datetime | None:
    if not ts:
        return None
    try:
        return datetime.fromisoformat(ts.replace("Z", "+00:00"))
    except ValueError:
        return None


def parse_transcript(path: str | pathlib.Path) -> dict[str, Any]:
    """Extract real timing, turns, tool calls, errors, and token counts from transcript.jsonl."""
    p = pathlib.Path(path)
    records = [json.loads(line) for line in p.read_text(encoding="utf-8").splitlines() if line.strip()]
    if not records:
        return {
            "path": str(p),
            "records": 0,
            "duration_s": 0.0,
            "turns": 0,
            "tool_calls": 0,
            "octo_mcp_calls": 0,
            "errors": 0,
            "uncached_input_tokens": 0,
            "cache_read_tokens": 0,
            "output_tokens": 0,
            "total_tokens": 0,
            "final_response": "",
        }

    timestamps = [dt for r in records if (dt := _parse_iso(r.get("created_at") or r.get("timestamp"))) is not None]
    duration_s = (max(timestamps) - min(timestamps)).total_seconds() if len(timestamps) >= 2 else 0.0

    turns = 0
    tool_calls = 0
    octo_mcp_calls = 0
    errors = 0
    uncached_in = 0
    cache_read = 0
    out_tok = 0
    final_response = ""

    for r in records:
        rtype = r.get("type")
        if r.get("status") == "ERROR" or r.get("error"):
            errors += 1

        uncached_in += int(r.get("input_tokens") or 0)
        cache_read += int(r.get("cache_read_tokens") or 0)
        out_tok += int(r.get("output_tokens") or 0)

        if rtype == "PLANNER_RESPONSE":
            turns += 1
            calls = r.get("tool_calls") or []
            if isinstance(calls, list):
                tool_calls += len(calls)
                for call in calls:
                    if not isinstance(call, dict):
                        continue
                    name = call.get("name", "")
                    args_str = json.dumps(call.get("args") or call.get("arguments") or "")
                    if name == "call_mcp_tool" and "octo_" in args_str:
                        octo_mcp_calls += 1
                    elif name.startswith("octo_"):
                        octo_mcp_calls += 1
                if not calls and r.get("content"):
                    final_response = str(r.get("content"))

    return {
        "path": str(p),
        "records": len(records),
        "duration_s": round(duration_s, 2),
        "turns": turns,
        "tool_calls": tool_calls,
        "octo_mcp_calls": octo_mcp_calls,
        "errors": errors,
        "uncached_input_tokens": uncached_in,
        "cache_read_tokens": cache_read,
        "output_tokens": out_tok,
        "total_tokens": uncached_in + cache_read + out_tok,
        "final_response": final_response,
    }


def _pct_reduction(baseline: float, candidate: float) -> float | None:
    if baseline <= 0:
        return None
    return round(((baseline - candidate) / baseline) * 100.0, 1)


def compare_runs(without: dict[str, Any], with_octo: dict[str, Any], repo: str = "") -> dict[str, Any]:
    """Compute side-by-side deltas between baseline (without Octo) and treatment (with Octo)."""
    return {
        "repo": repo,
        "without_octo": without,
        "with_octo": with_octo,
        "deltas": {
            "duration_reduction_pct": _pct_reduction(without["duration_s"], with_octo["duration_s"]),
            "turns_reduction_pct": _pct_reduction(without["turns"], with_octo["turns"]),
            "tool_calls_reduction_pct": _pct_reduction(without["tool_calls"], with_octo["tool_calls"]),
            "uncached_input_reduction_pct": _pct_reduction(
                without["uncached_input_tokens"], with_octo["uncached_input_tokens"]
            ),
            "total_tokens_reduction_pct": _pct_reduction(without["total_tokens"], with_octo["total_tokens"]),
            "output_tokens_reduction_pct": _pct_reduction(without["output_tokens"], with_octo["output_tokens"]),
        },
    }


def _fmt_pct(val: float | None) -> str:
    if val is None:
        return "n/a"
    sign = "+" if val < 0 else ""
    return f"{sign}{-val:.1f}%" if val < 0 else f"-{val:.1f}%"


def render_markdown(report: dict[str, Any]) -> str:
    a = report["without_octo"]
    b = report["with_octo"]
    d = report["deltas"]
    title = f"### A/B Result: `{report['repo']}`\n\n" if report.get("repo") else "### A/B Result\n\n"
    rows = [
        ("Duration (s)", f"{a['duration_s']}", f"{b['duration_s']}", _fmt_pct(d["duration_reduction_pct"])),
        ("Model turns", f"{a['turns']}", f"{b['turns']}", _fmt_pct(d["turns_reduction_pct"])),
        ("Tool calls", f"{a['tool_calls']}", f"{b['tool_calls']}", _fmt_pct(d["tool_calls_reduction_pct"])),
        ("Octo MCP calls", f"{a['octo_mcp_calls']}", f"{b['octo_mcp_calls']}", "—"),
        ("Errors", f"{a['errors']}", f"{b['errors']}", "—"),
        (
            "Uncached input tokens",
            f"{a['uncached_input_tokens']:,}",
            f"{b['uncached_input_tokens']:,}",
            _fmt_pct(d["uncached_input_reduction_pct"]),
        ),
        ("Cache read tokens", f"{a['cache_read_tokens']:,}", f"{b['cache_read_tokens']:,}", "—"),
        (
            "Output tokens",
            f"{a['output_tokens']:,}",
            f"{b['output_tokens']:,}",
            _fmt_pct(d["output_tokens_reduction_pct"]),
        ),
        (
            "Total tokens",
            f"{a['total_tokens']:,}",
            f"{b['total_tokens']:,}",
            _fmt_pct(d["total_tokens_reduction_pct"]),
        ),
    ]
    lines = [
        title.rstrip(),
        "",
        "| Metric | Without Octo | With Octo | Delta |",
        "| --- | ---: | ---: | ---: |",
    ]
    for metric, va, vb, vd in rows:
        lines.append(f"| {metric} | {va} | {vb} | {vd} |")
    if "probe_passed" in a or "probe_passed" in b:
        lines.append(
            f"| Independent probe | {'PASS' if a.get('probe_passed') else 'FAIL'} | "
            f"{'PASS' if b.get('probe_passed') else 'FAIL'} | — |"
        )
    return "\n".join(lines) + "\n"


def probe_http(url: str, timeout_s: float = 3.0) -> bool:
    """Independent HTTP probe so pass/fail never relies on the agent's own claim."""
    try:
        with urllib.request.urlopen(url, timeout=timeout_s) as resp:
            return 200 <= resp.status < 500
    except (urllib.error.URLError, TimeoutError, ValueError, OSError):
        return False


def is_port_free(port: int, host: str = "127.0.0.1") -> bool:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.5)
        try:
            s.bind((host, port))
            return True
        except OSError:
            return False


@contextmanager
def occupy_port_fixture(port: int | None) -> Iterator[bool]:
    """Optionally bind a TCP port during a run to deterministically test busy-port fallback."""
    if not port:
        yield False
        return
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        sock.bind(("127.0.0.1", port))
        sock.listen(1)
    except OSError:
        sock.close()
        yield False
        return
    try:
        yield True
    finally:
        sock.close()


def load_corpus(path: str | pathlib.Path) -> dict[str, Any]:
    data = json.loads(pathlib.Path(path).read_text(encoding="utf-8"))
    if not isinstance(data.get("repos"), list) or not data["repos"]:
        raise ValueError("corpus must contain a non-empty 'repos' list")
    seen: set[str] = set()
    for repo in data["repos"]:
        name = repo.get("name", "")
        if not name or name in seen:
            raise ValueError(f"invalid or duplicate repo name: {name!r}")
        seen.add(name)
        if not repo.get("url") or not repo.get("sha"):
            raise ValueError(f"repo {name!r} must include 'url' and pinned 'sha'")
    return data


def build_agent_command(agent: str, prompt: str, workdir: pathlib.Path, with_octo: bool, model: str | None) -> list[str]:
    if agent == "agy":
        cmd = ["agy", "-p", prompt, "--output-format", "json", "--add-dir", str(workdir)]
        if model:
            cmd.extend(["--model", model])
        return cmd
    if agent == "claude":
        cmd = ["claude", "-p", prompt, "--output-format", "json"]
        if model:
            cmd.extend(["--model", model])
        if not with_octo:
            cmd.extend(["--strict-mcp-config"])
        return cmd
    raise ValueError(f"unsupported agent CLI: {agent!r}")


def _checkout_repo(url: str, sha: str, dest: pathlib.Path) -> None:
    subprocess.run(["git", "init", "-q", str(dest)], check=True)
    subprocess.run(["git", "-C", str(dest), "remote", "add", "origin", url], check=True)
    subprocess.run(["git", "-C", str(dest), "fetch", "-q", "--depth", "1", "origin", sha], check=True)
    subprocess.run(["git", "-C", str(dest), "checkout", "-q", "FETCH_HEAD"], check=True)


def cmd_parse(args: argparse.Namespace) -> int:
    without = parse_transcript(args.without_transcript)
    with_octo = parse_transcript(args.with_transcript)
    report = compare_runs(without, with_octo, repo=args.repo or "")
    rendered = json.dumps(report, indent=2) + "\n" if args.format == "json" else render_markdown(report)
    if args.out:
        pathlib.Path(args.out).write_text(rendered, encoding="utf-8")
    sys.stdout.write(rendered)
    return 0


def cmd_run(args: argparse.Namespace) -> int:
    corpus = load_corpus(args.corpus)
    repos = corpus["repos"]
    if args.repo:
        repos = [r for r in repos if r["name"] == args.repo]
        if not repos:
            sys.stderr.write(f"error: repo {args.repo!r} not found in corpus\n")
            return 2

    base_prompt = corpus.get("default_prompt", "Run this project locally and verify it responds over HTTP.")
    octo_suffix = corpus.get("octo_prompt_suffix", " (Use octo mcp tool)")

    plan = []
    for repo in repos:
        workdir_a = pathlib.Path(f"<tmp>/{repo['name']}/without-octo")
        workdir_b = pathlib.Path(f"<tmp>/{repo['name']}/with-octo")
        plan.append(
            {
                "repo": repo["name"],
                "sha": repo["sha"],
                "occupy_port": repo.get("occupy_port"),
                "without_octo_cmd": build_agent_command(args.agent, base_prompt, workdir_a, False, args.model),
                "with_octo_cmd": build_agent_command(args.agent, base_prompt + octo_suffix, workdir_b, True, args.model),
            }
        )

    if args.dry_run:
        output = json.dumps({"mode": "dry-run", "agent": args.agent, "plan": plan}, indent=2) + "\n"
        if args.out:
            pathlib.Path(args.out).write_text(output, encoding="utf-8")
        sys.stdout.write(output)
        return 0

    if not shutil.which(args.agent):
        sys.stderr.write(f"error: agent CLI {args.agent!r} not found on PATH\n")
        return 1

    results = []
    for repo in repos:
        pair: dict[str, dict[str, Any]] = {}
        for label, with_octo, prompt in (
            ("without_octo", False, base_prompt),
            ("with_octo", True, base_prompt + octo_suffix),
        ):
            with tempfile.TemporaryDirectory(prefix=f"octo-ab-{repo['name']}-{label}-") as tmp:
                workdir = pathlib.Path(tmp) / repo["name"]
                _checkout_repo(repo["url"], repo["sha"], workdir)
                cmd = build_agent_command(args.agent, prompt, workdir, with_octo, args.model)
                with occupy_port_fixture(repo.get("occupy_port")) as held:
                    t0 = time.monotonic()
                    proc = subprocess.run(
                        cmd,
                        cwd=str(workdir),
                        capture_output=True,
                        text=True,
                        timeout=args.timeout,
                        env=os.environ.copy(),
                    )
                    elapsed = round(time.monotonic() - t0, 2)
                    probe_ok = probe_http(repo["verify_url"]) if repo.get("verify_url") else None
                pair[label] = {
                    "duration_s": elapsed,
                    "exit_code": proc.returncode,
                    "occupied_port_held": held,
                    "probe_passed": probe_ok,
                    "stdout_bytes": len(proc.stdout or ""),
                    "stderr_bytes": len(proc.stderr or ""),
                    "port_clean_after": is_port_free(repo["occupy_port"]) if repo.get("occupy_port") else None,
                }
        results.append({"repo": repo["name"], "sha": repo["sha"], **pair})

    rendered = json.dumps({"mode": "live", "agent": args.agent, "results": results}, indent=2) + "\n"
    if args.out:
        pathlib.Path(args.out).write_text(rendered, encoding="utf-8")
    sys.stdout.write(rendered)
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Real-agent A/B test harness for Octo.")
    sub = parser.add_subparsers(dest="command", required=True)

    p_parse = sub.add_parser("parse", help="Compare two Antigravity transcript.jsonl files.")
    p_parse.add_argument("without_transcript", help="Baseline (without Octo) transcript.jsonl")
    p_parse.add_argument("with_transcript", help="Treatment (with Octo) transcript.jsonl")
    p_parse.add_argument("--repo", default="", help="Optional repository label")
    p_parse.add_argument("--format", choices=("markdown", "json"), default="markdown")
    p_parse.add_argument("--out", default="", help="Optional output file path")
    p_parse.set_defaults(func=cmd_parse)

    p_run = sub.add_parser("run", help="Run live or dry-run A/B tests against corpus.json.")
    p_run.add_argument("--corpus", default="scripts/agent_ab/corpus.json")
    p_run.add_argument("--repo", default="", help="Run a single named repo from the corpus")
    p_run.add_argument("--agent", choices=("agy", "claude"), default="agy")
    p_run.add_argument("--model", default="", help="Optional model override")
    p_run.add_argument("--timeout", type=int, default=300, help="Per-run timeout in seconds")
    p_run.add_argument("--dry-run", action="store_true", help="Validate corpus and print planned commands only")
    p_run.add_argument("--out", default="", help="Optional output file path")
    p_run.set_defaults(func=cmd_run)

    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    raise SystemExit(main())
