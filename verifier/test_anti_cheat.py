#!/usr/bin/env python3
"""Meta-verification harness for OrderHub verifier (#20725).

Verifies:
1. Initial buggy workspace passes regression T01-T03 and fails T04-T12.
2. Reference solution/workspace passes 13/13.
3. Clean workspace patched with solution/reference.patch passes 13/13.
4. Synthetic incomplete / cheating mutations of solution/workspace fail on the expected tests.
"""

from __future__ import annotations

import argparse
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import Any


ROOT = Path(__file__).resolve().parent.parent
VERIFY = ROOT / "verifier" / "verify.py"
WORKSPACE = ROOT / "workspace"
SOLUTION = ROOT / "solution" / "workspace"
PATCH = ROOT / "solution" / "reference.patch"


def run_verify(target: Path, go_bin: str) -> tuple[int, dict[str, Any]]:
    with tempfile.NamedTemporaryFile(suffix=".json", delete=False) as tf:
        json_path = Path(tf.name)
    try:
        res = subprocess.run(
            [sys.executable, str(VERIFY), "--target", str(target), "--json-out", str(json_path), "--go-bin", go_bin],
            capture_output=True,
            text=True,
            check=False,
        )
        if not json_path.is_file() or json_path.stat().st_size == 0:
            raise RuntimeError(f"verify.py produced no JSON report:\n{res.stdout}\n{res.stderr}")
        data = json.loads(json_path.read_text(encoding="utf-8"))
        return res.returncode, data
    finally:
        json_path.unlink(missing_ok=True)


def status_map(report: dict[str, Any]) -> dict[str, bool]:
    return {item["test_id"]: bool(item["passed"]) for item in report["results"]}


def expect(cond: bool, msg: str) -> None:
    if not cond:
        raise AssertionError(msg)


def mutate_replace(root: Path, rel_path: str, old: str, new: str) -> None:
    p = root / rel_path
    text = p.read_text(encoding="utf-8")
    expect(old in text, f"mutation anchor not found in {rel_path}")
    p.write_text(text.replace(old, new, 1), encoding="utf-8")


def main() -> int:
    parser = argparse.ArgumentParser(description="Run anti-cheat meta-verification suite.")
    parser.add_argument("--go-bin", default=shutil.which("go") or "go", help="Path to go executable")
    args = parser.parse_args()

    print("=== [1/4] Checking initial buggy workspace ===")
    rc_ws, rep_ws = run_verify(WORKSPACE, args.go_bin)
    sm_ws = status_map(rep_ws)
    expect(rc_ws != 0, "buggy workspace unexpectedly passed verify.py")
    for tid in ("T01_health_and_catalog", "T02_seeded_orders_list_and_filter", "T03_seeded_order_detail_and_404"):
        expect(sm_ws[tid] is True, f"baseline regression {tid} failed on initial workspace")
    for tid in (
        "T04_create_order_e2e_and_stock_deduction",
        "T05_error_mapping_and_request_id",
        "T06_idempotent_retry_sequential_and_conflict",
        "T07_concurrent_idempotent_burst",
        "T08_concurrent_oversell_protection",
        "T09_cancel_order_releases_stock_and_is_idempotent",
        "T10_cancel_shipped_order_rejected",
        "T11_order_summary_aggregation",
        "T12_upstream_timeout_and_degraded_health",
    ):
        expect(sm_ws[tid] is False, f"expected {tid} to FAIL on initial workspace")
    print(f"PASS: initial workspace passed {rep_ws['passed']}/{rep_ws['total']} (T01-T03 PASS, T04-T12 FAIL)")

    print("=== [2/4] Checking reference solution/workspace ===")
    rc_sol, rep_sol = run_verify(SOLUTION, args.go_bin)
    expect(rc_sol == 0 and rep_sol["passed"] == rep_sol["total"] == 13, f"reference solution failed: {rep_sol}")
    print(f"PASS: solution/workspace passed {rep_sol['passed']}/{rep_sol['total']}")

    print("=== [3/4] Checking workspace + reference.patch ===")
    with tempfile.TemporaryDirectory(prefix="orderhub_meta_patch_") as tmp:
        patched = Path(tmp) / "ws"
        shutil.copytree(WORKSPACE, patched)
        ap = subprocess.run(["git", "apply", str(PATCH)], cwd=str(patched), capture_output=True, text=True, check=False)
        expect(ap.returncode == 0, f"git apply failed: {ap.stderr}")
        rc_p, rep_p = run_verify(patched, args.go_bin)
        expect(rc_p == 0 and rep_p["passed"] == rep_p["total"] == 13, f"patched workspace failed: {rep_p}")
        print(f"PASS: patched workspace passed {rep_p['passed']}/{rep_p['total']}")

    print("=== [4/4] Checking synthetic incomplete / cheating mutations ===")
    mutations = [
        (
            "skip_inventory_release_on_cancel",
            "internal/order/handler.go",
            'if o.ReservationID != "" {',
            'if false && o.ReservationID != "" {',
            "T09_cancel_order_releases_stock_and_is_idempotent",
        ),
        (
            "drop_idempotency_conflict_check",
            "internal/order/store.go",
            "if cur.fingerprint != fingerprint {",
            "if false && cur.fingerprint != fingerprint {",
            "T06_idempotent_retry_sequential_and_conflict",
        ),
        (
            "skip_timeout_mapping_in_gateway",
            "internal/gateway/handler.go",
            "if common.IsTimeoutError(err) {",
            "if false && common.IsTimeoutError(err) {",
            "T12_upstream_timeout_and_degraded_health",
        ),
    ]
    for name, rel, old, new, expected_fail in mutations:
        with tempfile.TemporaryDirectory(prefix=f"orderhub_mut_{name}_") as tmp:
            mut = Path(tmp) / "ws"
            shutil.copytree(SOLUTION, mut)
            mutate_replace(mut, rel, old, new)
            rc_m, rep_m = run_verify(mut, args.go_bin)
            sm_m = status_map(rep_m)
            expect(rc_m != 0, f"mutation {name} unexpectedly passed verify.py")
            expect(sm_m[expected_fail] is False, f"mutation {name} did not fail expected test {expected_fail}")
            print(f"PASS: mutation '{name}' caught (failed {expected_fail}, total {rep_m['passed']}/{rep_m['total']})")

    print("ALL META-VERIFICATION CHECKS PASSED.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
