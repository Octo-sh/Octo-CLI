#!/usr/bin/env python3
"""Offline unit tests for scripts/agent_ab/ab_harness.py (zero network or tokens)."""

from __future__ import annotations

import http.server
import json
import pathlib
import tempfile
import threading
import unittest

import ab_harness


class TestAgentABHarness(unittest.TestCase):
    def _write_jsonl(self, path: pathlib.Path, rows: list[dict]) -> None:
        path.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")

    def test_parse_and_compare_transcripts(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            a_path = root / "without.jsonl"
            b_path = root / "with.jsonl"
            self._write_jsonl(
                a_path,
                [
                    {"type": "USER_INPUT", "created_at": "2026-12-26T00:00:00Z"},
                    {
                        "type": "PLANNER_RESPONSE",
                        "created_at": "2026-12-26T00:00:20Z",
                        "input_tokens": 1000,
                        "cache_read_tokens": 4000,
                        "output_tokens": 200,
                        "tool_calls": [{"name": "run_command", "args": {"CommandLine": "ls"}}],
                    },
                    {
                        "type": "PLANNER_RESPONSE",
                        "created_at": "2026-12-26T00:01:00Z",
                        "input_tokens": 500,
                        "cache_read_tokens": 6000,
                        "output_tokens": 300,
                        "tool_calls": [],
                        "content": "Running on port 3001",
                    },
                ],
            )
            self._write_jsonl(
                b_path,
                [
                    {"type": "USER_INPUT", "created_at": "2026-12-26T00:00:00Z"},
                    {
                        "type": "PLANNER_RESPONSE",
                        "created_at": "2026-12-26T00:00:30Z",
                        "input_tokens": 600,
                        "cache_read_tokens": 2000,
                        "output_tokens": 100,
                        "tool_calls": [
                            {"name": "call_mcp_tool", "args": {"ToolName": "octo_inspect"}},
                            {"name": "call_mcp_tool", "args": {"ToolName": "octo_run_and_verify"}},
                        ],
                    },
                    {"type": "GENERIC", "status": "ERROR", "error": "PORT_CONFLICT"},
                ],
            )

            a = ab_harness.parse_transcript(a_path)
            b = ab_harness.parse_transcript(b_path)
            self.assertEqual(a["duration_s"], 60.0)
            self.assertEqual(a["turns"], 2)
            self.assertEqual(a["tool_calls"], 1)
            self.assertEqual(a["octo_mcp_calls"], 0)
            self.assertEqual(a["total_tokens"], 12000)

            self.assertEqual(b["duration_s"], 30.0)
            self.assertEqual(b["turns"], 1)
            self.assertEqual(b["tool_calls"], 2)
            self.assertEqual(b["octo_mcp_calls"], 2)
            self.assertEqual(b["errors"], 1)
            self.assertEqual(b["total_tokens"], 2700)

            report = ab_harness.compare_runs(a, b, repo="demo")
            self.assertEqual(report["deltas"]["duration_reduction_pct"], 50.0)
            self.assertEqual(report["deltas"]["total_tokens_reduction_pct"], 77.5)

            md = ab_harness.render_markdown(report)
            self.assertIn("### A/B Result: `demo`", md)
            self.assertIn("-77.5%", md)
            self.assertIn("Octo MCP calls", md)

    def test_corpus_valid(self) -> None:
        corpus_path = pathlib.Path(__file__).parent / "corpus.json"
        corpus = ab_harness.load_corpus(corpus_path)
        names = [r["name"] for r in corpus["repos"]]
        self.assertIn("expense-tracker-mern", names)
        self.assertGreaterEqual(len(names), 5)
        for repo in corpus["repos"]:
            self.assertEqual(len(repo["sha"]), 40)

    def test_probe_http_and_occupy_port(self) -> None:
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802
                self.send_response(200)
                self.end_headers()

            def log_message(self, fmt: str, *args: object) -> None:
                return

        srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        port = srv.server_address[1]
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        try:
            self.assertTrue(ab_harness.probe_http(f"http://127.0.0.1:{port}"))
            self.assertFalse(ab_harness.is_port_free(port))
        finally:
            srv.shutdown()
            srv.server_close()

        self.assertFalse(ab_harness.probe_http(f"http://127.0.0.1:{port}", timeout_s=0.5))

    def test_dry_run_exits_zero(self) -> None:
        corpus_path = str(pathlib.Path(__file__).parent / "corpus.json")
        rc = ab_harness.main(["run", "--corpus", corpus_path, "--repo", "expense-tracker-mern", "--dry-run"])
        self.assertEqual(rc, 0)


if __name__ == "__main__":
    unittest.main()
