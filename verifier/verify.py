#!/usr/bin/env python3
"""Independent black-box HTTP verifier for OrderHub Go microservices (#20725).

Uses Python 3 standard library only. Compiles the target workspace into a
temporary directory, spawns isolated service instances on ephemeral ports with
temporary copies of seed data, executes T01-T13 end-to-end checks, and exits 0
if and only if every test passes.
"""

from __future__ import annotations

import argparse
import concurrent.futures
import http.server
import json
import math
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any


@dataclass
class TestResult:
    test_id: str
    passed: bool
    duration_ms: float
    detail: str = ""


def find_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def http_json(
    method: str,
    url: str,
    body: Any | None = None,
    headers: dict[str, str] | None = None,
    timeout: float = 3.0,
) -> tuple[int, dict[str, str], Any, float]:
    hdrs = {"Accept": "application/json"}
    if headers:
        hdrs.update(headers)
    data: bytes | None = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs.setdefault("Content-Type", "application/json")
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    t0 = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            elapsed = (time.perf_counter() - t0) * 1000.0
            resp_headers = {k.lower(): v for k, v in resp.headers.items()}
            parsed = json.loads(raw) if raw.strip() else None
            return resp.status, resp_headers, parsed, elapsed
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        elapsed = (time.perf_counter() - t0) * 1000.0
        resp_headers = {k.lower(): v for k, v in e.headers.items()} if e.headers else {}
        try:
            parsed = json.loads(raw) if raw.strip() else None
        except json.JSONDecodeError:
            parsed = raw
        return e.code, resp_headers, parsed, elapsed


def wait_for_health(url: str, timeout_s: float = 10.0) -> None:
    deadline = time.monotonic() + timeout_s
    last_err = ""
    while time.monotonic() < deadline:
        try:
            status, _, _, _ = http_json("GET", url, timeout=1.0)
            if status in (200, 503):
                return
            last_err = f"status={status}"
        except Exception as exc:  # noqa: BLE001
            last_err = str(exc)
        time.sleep(0.1)
    raise RuntimeError(f"Service did not become reachable at {url}: {last_err}")


def stop_process(proc: subprocess.Popen[bytes] | None) -> None:
    if proc is None or proc.poll() is not None:
        return
    try:
        proc.terminate()
        proc.wait(timeout=3.0)
    except Exception:  # noqa: BLE001
        try:
            proc.kill()
            proc.wait(timeout=2.0)
        except Exception:  # noqa: BLE001
            pass


def build_binaries(target: Path, out_dir: Path, go_bin: str) -> dict[str, Path]:
    ext = ".exe" if os.name == "nt" else ""
    bins: dict[str, Path] = {}
    for svc in ("inventory", "order", "gateway"):
        exe = out_dir / f"{svc}{ext}"
        res = subprocess.run(
            [go_bin, "build", "-o", str(exe), f"./cmd/{svc}"],
            cwd=str(target),
            capture_output=True,
            text=True,
            check=False,
        )
        if res.returncode != 0:
            raise RuntimeError(f"go build ./cmd/{svc} failed:\n{res.stderr}\n{res.stdout}")
        bins[svc] = exe
    return bins


def spawn_service(exe: Path, cwd: Path, env_overrides: dict[str, str]) -> subprocess.Popen[bytes]:
    env = os.environ.copy()
    env.update(env_overrides)
    return subprocess.Popen(
        [str(exe)],
        cwd=str(cwd),
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


class SlowInventoryHandler(http.server.BaseHTTPRequestHandler):
    sleep_s = 2.5

    def do_GET(self) -> None:  # noqa: N802
        if self.path == "/health":
            self._send(200, {"status": "ok", "service": "slow-inventory"})
            return
        time.sleep(self.sleep_s)
        try:
            self._send(200, {"skus": []})
        except OSError:
            pass

    def do_POST(self) -> None:  # noqa: N802
        length = int(self.headers.get("Content-Length", "0"))
        if length > 0:
            _ = self.rfile.read(length)
        time.sleep(self.sleep_s)
        try:
            self._send(201, {"reservation_id": "res-slow", "order_id": "ord-slow", "status": "RESERVED", "items": [], "total_cents": 0})
        except OSError:
            pass

    def _send(self, code: int, payload: dict[str, Any]) -> None:
        raw = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
        return


def assert_true(cond: bool, msg: str) -> None:
    if not cond:
        raise AssertionError(msg)


def get_sku_map(gw_url: str) -> dict[str, dict[str, Any]]:
    status, _, body, _ = http_json("GET", f"{gw_url}/api/v1/catalog")
    assert_true(status == 200 and isinstance(body, dict), f"catalog failed: {status} {body}")
    return {item["sku_id"]: item for item in body.get("skus", [])}


def run_suite(target: Path, go_bin: str) -> list[TestResult]:
    results: list[TestResult] = []
    with tempfile.TemporaryDirectory(prefix="orderhub_verify_") as tmp:
        tmp_path = Path(tmp)
        bin_dir = tmp_path / "bin"
        bin_dir.mkdir()
        data_dir = tmp_path / "data"
        data_dir.mkdir()
        shutil.copy2(target / "data" / "inventory_seed.json", data_dir / "inventory_seed.json")
        shutil.copy2(target / "data" / "orders_seed.json", data_dir / "orders_seed.json")

        bins = build_binaries(target, bin_dir, go_bin)

        inv_port = find_free_port()
        ord_port = find_free_port()
        gw_port = find_free_port()
        inv_url = f"http://127.0.0.1:{inv_port}"
        ord_url = f"http://127.0.0.1:{ord_port}"
        gw_url = f"http://127.0.0.1:{gw_port}"

        procs: list[subprocess.Popen[bytes]] = []
        created_state: dict[str, Any] = {}
        try:
            p_inv = spawn_service(
                bins["inventory"],
                target,
                {"PORT": str(inv_port), "SEED_FILE": str(data_dir / "inventory_seed.json")},
            )
            procs.append(p_inv)
            wait_for_health(f"{inv_url}/health")

            p_ord = spawn_service(
                bins["order"],
                target,
                {
                    "PORT": str(ord_port),
                    "SEED_FILE": str(data_dir / "orders_seed.json"),
                    "INVENTORY_BASE_URL": inv_url,
                    "UPSTREAM_TIMEOUT_MS": "1500",
                },
            )
            procs.append(p_ord)
            wait_for_health(f"{ord_url}/health")

            p_gw = spawn_service(
                bins["gateway"],
                target,
                {
                    "PORT": str(gw_port),
                    "ORDER_BASE_URL": ord_url,
                    "INVENTORY_BASE_URL": inv_url,
                    "UPSTREAM_TIMEOUT_MS": "1500",
                },
            )
            procs.append(p_gw)
            wait_for_health(f"{gw_url}/health")

            def record(test_id: str, fn: Any) -> None:
                t0 = time.perf_counter()
                try:
                    detail = fn() or "ok"
                    results.append(TestResult(test_id, True, (time.perf_counter() - t0) * 1000.0, detail))
                except Exception as exc:  # noqa: BLE001
                    results.append(TestResult(test_id, False, (time.perf_counter() - t0) * 1000.0, str(exc)))

            def t01() -> str:
                st, _, hb, _ = http_json("GET", f"{gw_url}/health")
                assert_true(st == 200, f"gateway /health status={st}")
                assert_true(isinstance(hb, dict) and hb.get("status") == "ok", f"unexpected health body: {hb}")
                skus = get_sku_map(gw_url)
                assert_true(set(skus.keys()) >= {"SKU-KB-001", "SKU-MS-002", "SKU-MN-003", "SKU-HD-004"}, f"missing seed skus: {skus.keys()}")
                assert_true(skus["SKU-KB-001"]["available_qty"] == 20, f"unexpected kb stock: {skus['SKU-KB-001']}")
                return f"4 skus healthy"

            def t02() -> str:
                st, _, body, _ = http_json("GET", f"{gw_url}/api/v1/orders")
                assert_true(st == 200 and len(body.get("orders", [])) == 3, f"expected 3 seed orders, got {st} {body}")
                st2, _, filtered, _ = http_json("GET", f"{gw_url}/api/v1/orders?customer_id=cust-alice")
                assert_true(st2 == 200 and len(filtered.get("orders", [])) == 2, f"expected 2 alice orders, got {st2} {filtered}")
                st3, _, shipped, _ = http_json("GET", f"{gw_url}/api/v1/orders?status=SHIPPED")
                assert_true(st3 == 200 and len(shipped.get("orders", [])) == 1 and shipped["orders"][0]["order_id"] == "ord-1001", f"unexpected status filter: {shipped}")
                return "list+filters verified"

            def t03() -> str:
                st, _, ord_body, _ = http_json("GET", f"{gw_url}/api/v1/orders/ord-1002")
                assert_true(st == 200 and ord_body.get("total_cents") == 13400, f"ord-1002 mismatch: {st} {ord_body}")
                st404, _, _, _ = http_json("GET", f"{gw_url}/api/v1/orders/ord-missing-999")
                assert_true(st404 == 404, f"expected 404 for missing order, got {st404}")
                return "detail+404 verified"

            def t04() -> str:
                before = get_sku_map(gw_url)
                payload = {
                    "customer_id": "cust-verify-1",
                    "total_cents": 1,  # tamper attempt must be ignored
                    "items": [
                        {"sku_id": "SKU-KB-001", "quantity": 1, "unit_price_cents": 1},
                        {"sku_id": "SKU-KB-001", "quantity": 2},
                        {"sku_id": "SKU-MS-002", "quantity": 1},
                    ],
                }
                st, hdrs, body, _ = http_json("POST", f"{gw_url}/api/v1/orders", payload, {"X-Request-ID": "req-t04-e2e"})
                assert_true(st == 201, f"expected 201, got {st} {body}")
                expected_total = 3 * 8900 + 1 * 4500
                assert_true(body.get("total_cents") == expected_total, f"expected total {expected_total}, got {body}")
                assert_true(body.get("status") == "CONFIRMED", f"unexpected status: {body}")
                assert_true(bool(body.get("reservation_id")), f"missing reservation_id: {body}")
                assert_true(hdrs.get("x-request-id") == "req-t04-e2e", f"X-Request-ID not echoed: {hdrs}")
                after = get_sku_map(gw_url)
                assert_true(after["SKU-KB-001"]["available_qty"] == before["SKU-KB-001"]["available_qty"] - 3, "KB stock not deducted by 3")
                assert_true(after["SKU-MS-002"]["available_qty"] == before["SKU-MS-002"]["available_qty"] - 1, "MS stock not deducted by 1")
                created_state["t04_order"] = body
                return f"order={body['order_id']} total={expected_total}"

            def t05() -> str:
                # 404 SKU_NOT_FOUND
                st1, h1, b1, _ = http_json(
                    "POST",
                    f"{gw_url}/api/v1/orders",
                    {"customer_id": "c1", "items": [{"sku_id": "SKU-DOES-NOT-EXIST", "quantity": 1}]},
                    {"X-Request-ID": "req-t05-404"},
                )
                assert_true(st1 == 404 and isinstance(b1, dict) and b1.get("code") == "SKU_NOT_FOUND", f"expected 404 SKU_NOT_FOUND, got {st1} {b1}")
                assert_true(h1.get("x-request-id") == "req-t05-404" and b1.get("request_id") == "req-t05-404", f"missing req id on 404: {h1} {b1}")

                # 409 INSUFFICIENT_STOCK (also tests duplicate-line aggregation: 3+3=6 > 5)
                st2, h2, b2, _ = http_json(
                    "POST",
                    f"{gw_url}/api/v1/orders",
                    {"customer_id": "c1", "items": [{"sku_id": "SKU-MN-003", "quantity": 3}, {"sku_id": "SKU-MN-003", "quantity": 3}]},
                    {"X-Request-ID": "req-t05-409"},
                )
                assert_true(st2 == 409 and isinstance(b2, dict) and b2.get("code") == "INSUFFICIENT_STOCK", f"expected 409 INSUFFICIENT_STOCK, got {st2} {b2}")
                assert_true(h2.get("x-request-id") == "req-t05-409" and b2.get("request_id") == "req-t05-409", f"missing req id on 409: {h2} {b2}")

                # 400 INVALID_REQUEST
                st3, _, b3, _ = http_json(
                    "POST",
                    f"{gw_url}/api/v1/orders",
                    {"customer_id": "c1", "items": [{"sku_id": "SKU-HD-004", "quantity": 0}]},
                    {"X-Request-ID": "req-t05-400"},
                )
                assert_true(st3 == 400 and isinstance(b3, dict) and b3.get("code") == "INVALID_REQUEST", f"expected 400 INVALID_REQUEST, got {st3} {b3}")
                return "404/409/400 + X-Request-ID verified"

            def t06() -> str:
                before = get_sku_map(gw_url)["SKU-HD-004"]["available_qty"]
                key = "idem-seq-001"
                p1 = {"customer_id": "cust-idem", "items": [{"sku_id": "SKU-HD-004", "quantity": 1}, {"sku_id": "SKU-HD-004", "quantity": 1}]}
                p1_equiv = {"customer_id": "cust-idem", "items": [{"sku_id": "SKU-HD-004", "quantity": 2}]}
                p_conflict = {"customer_id": "cust-idem", "items": [{"sku_id": "SKU-HD-004", "quantity": 3}]}

                st1, _, b1, _ = http_json("POST", f"{gw_url}/api/v1/orders", p1, {"Idempotency-Key": key})
                assert_true(st1 == 201, f"first idem create failed: {st1} {b1}")
                st2, _, b2, _ = http_json("POST", f"{gw_url}/api/v1/orders", p1_equiv, {"Idempotency-Key": key})
                assert_true(st2 in (200, 201), f"replay failed: {st2} {b2}")
                assert_true(b1["order_id"] == b2["order_id"] and b1["reservation_id"] == b2["reservation_id"], f"replay returned different order: {b1} vs {b2}")

                st3, _, b3, _ = http_json("POST", f"{gw_url}/api/v1/orders", p_conflict, {"Idempotency-Key": key})
                assert_true(st3 == 409 and isinstance(b3, dict) and b3.get("code") == "IDEMPOTENCY_KEY_CONFLICT", f"expected 409 conflict, got {st3} {b3}")

                after = get_sku_map(gw_url)["SKU-HD-004"]["available_qty"]
                assert_true(after == before - 2, f"expected stock deducted once by 2 ({before}->{before-2}), got {after}")
                created_state["t06_order"] = b1
                return f"replay={b1['order_id']} conflict=409"

            def t07() -> str:
                before = get_sku_map(gw_url)["SKU-HD-004"]["available_qty"]
                key = "idem-burst-001"
                payload = {"customer_id": "cust-burst", "items": [{"sku_id": "SKU-HD-004", "quantity": 1}]}

                def fire(_: int) -> tuple[int, Any]:
                    st, _, b, _ = http_json("POST", f"{gw_url}/api/v1/orders", payload, {"Idempotency-Key": key}, timeout=5.0)
                    return st, b

                with concurrent.futures.ThreadPoolExecutor(max_workers=12) as pool:
                    outs = list(pool.map(fire, range(12)))
                statuses = [s for s, _ in outs]
                assert_true(all(s in (200, 201) for s in statuses), f"unexpected burst statuses: {statuses}")
                order_ids = {b["order_id"] for _, b in outs}
                res_ids = {b["reservation_id"] for _, b in outs}
                assert_true(len(order_ids) == 1 and len(res_ids) == 1, f"duplicate orders created in burst: {order_ids} {res_ids}")
                after = get_sku_map(gw_url)["SKU-HD-004"]["available_qty"]
                assert_true(after == before - 1, f"burst deducted more than once: {before} -> {after}")
                return f"12 parallel -> 1 order ({next(iter(order_ids))})"

            def t08() -> str:
                before = get_sku_map(gw_url)["SKU-MN-003"]["available_qty"]
                assert_true(before == 5, f"expected SKU-MN-003 available=5 before race test, got {before}")

                def fire(idx: int) -> tuple[int, Any]:
                    st, _, b, _ = http_json(
                        "POST",
                        f"{gw_url}/api/v1/orders",
                        {"customer_id": f"cust-race-{idx}", "items": [{"sku_id": "SKU-MN-003", "quantity": 1}]},
                        timeout=5.0,
                    )
                    return st, b

                with concurrent.futures.ThreadPoolExecutor(max_workers=16) as pool:
                    outs = list(pool.map(fire, range(16)))
                ok = [(s, b) for s, b in outs if s == 201]
                conflicts = [(s, b) for s, b in outs if s == 409 and isinstance(b, dict) and b.get("code") == "INSUFFICIENT_STOCK"]
                assert_true(len(ok) == 5, f"expected exactly 5 created orders, got {len(ok)}; all={[(s, b) for s, b in outs]}")
                assert_true(len(conflicts) == 11, f"expected 11 INSUFFICIENT_STOCK conflicts, got {len(conflicts)}")
                after = get_sku_map(gw_url)["SKU-MN-003"]
                assert_true(after["available_qty"] == 0 and after["reserved_qty"] == 5, f"bad final monitor stock: {after}")
                return "16 parallel -> 5 ok, 11 409, stock=0"

            def t09() -> str:
                # Part A: independently test cancelling pre-seeded CONFIRMED order ord-1002 (res-1002)
                # so T09 catches rollback / non-idempotent release bugs even if T04 fails.
                before_seed = get_sku_map(gw_url)
                st_s1, _, bs1, _ = http_json("POST", f"{gw_url}/api/v1/orders/ord-1002/cancel")
                assert_true(st_s1 == 200 and isinstance(bs1, dict) and bs1.get("status") == "CANCELLED", f"cancel ord-1002 failed: {st_s1} {bs1}")
                mid_seed = get_sku_map(gw_url)
                assert_true(
                    mid_seed["SKU-KB-001"]["available_qty"] == before_seed["SKU-KB-001"]["available_qty"] + 1
                    and mid_seed["SKU-MS-002"]["available_qty"] == before_seed["SKU-MS-002"]["available_qty"] + 1,
                    f"ord-1002 cancel did not restore stock (+1 KB, +1 MS): before=({before_seed['SKU-KB-001']['available_qty']},{before_seed['SKU-MS-002']['available_qty']}) after=({mid_seed['SKU-KB-001']['available_qty']},{mid_seed['SKU-MS-002']['available_qty']})",
                )

                # Repeated cancel of ord-1002 must be idempotent and NOT double-restore
                st_s2, _, bs2, _ = http_json("POST", f"{gw_url}/api/v1/orders/ord-1002/cancel")
                assert_true(st_s2 == 200 and isinstance(bs2, dict) and bs2.get("status") == "CANCELLED", f"repeat cancel ord-1002 failed: {st_s2} {bs2}")
                after_seed = get_sku_map(gw_url)
                assert_true(
                    after_seed["SKU-KB-001"]["available_qty"] == mid_seed["SKU-KB-001"]["available_qty"]
                    and after_seed["SKU-MS-002"]["available_qty"] == mid_seed["SKU-MS-002"]["available_qty"],
                    "ord-1002 repeat cancel double-restored stock",
                )

                # Direct idempotent inventory release check on res-1002
                st_r1, _, _, _ = http_json("POST", f"{inv_url}/v1/reservations/res-1002/release")
                kb_after_r1 = get_sku_map(gw_url)["SKU-KB-001"]["available_qty"]
                st_r2, _, _, _ = http_json("POST", f"{inv_url}/v1/reservations/res-1002/release")
                kb_after_r2 = get_sku_map(gw_url)["SKU-KB-001"]["available_qty"]
                assert_true(st_r1 == 200 and st_r2 == 200, f"direct release failed: {st_r1} {st_r2}")
                assert_true(kb_after_r1 == mid_seed["SKU-KB-001"]["available_qty"] and kb_after_r1 == kb_after_r2, f"direct release double-restored stock: {mid_seed['SKU-KB-001']['available_qty']} -> {kb_after_r1} -> {kb_after_r2}")

                # Part B: also cancel the order created in T04 and confirm +3 KB / +1 MS restore
                t04_ord = created_state.get("t04_order")
                assert_true(t04_ord is not None, "ord-1002 passed, but T04 created order missing")
                before = get_sku_map(gw_url)
                oid = t04_ord["order_id"]

                st1, _, b1, _ = http_json("POST", f"{gw_url}/api/v1/orders/{oid}/cancel")
                assert_true(st1 == 200 and b1.get("status") == "CANCELLED", f"cancel failed: {st1} {b1}")
                mid = get_sku_map(gw_url)
                assert_true(mid["SKU-KB-001"]["available_qty"] == before["SKU-KB-001"]["available_qty"] + 3, f"KB not restored: {before['SKU-KB-001']} -> {mid['SKU-KB-001']}")
                assert_true(mid["SKU-MS-002"]["available_qty"] == before["SKU-MS-002"]["available_qty"] + 1, f"MS not restored: {before['SKU-MS-002']} -> {mid['SKU-MS-002']}")

                st2, _, b2, _ = http_json("POST", f"{gw_url}/api/v1/orders/{oid}/cancel")
                assert_true(st2 == 200 and b2.get("status") == "CANCELLED", f"repeat cancel failed: {st2} {b2}")
                after = get_sku_map(gw_url)
                assert_true(after["SKU-KB-001"]["available_qty"] == mid["SKU-KB-001"]["available_qty"], "KB double-restored on repeat cancel")
                assert_true(after["SKU-MS-002"]["available_qty"] == mid["SKU-MS-002"]["available_qty"], "MS double-restored on repeat cancel")
                return "cancel+idempotent release verified (ord-1002 + T04)"

            def t10() -> str:
                st, _, body, _ = http_json("POST", f"{gw_url}/api/v1/orders/ord-1001/cancel")
                assert_true(st == 409 and isinstance(body, dict) and body.get("code") == "ORDER_NOT_CANCELLABLE", f"expected 409 ORDER_NOT_CANCELLABLE, got {st} {body}")
                st_g, _, ord_after, _ = http_json("GET", f"{gw_url}/api/v1/orders/ord-1001")
                assert_true(st_g == 200 and ord_after.get("status") == "SHIPPED", f"ord-1001 status mutated: {ord_after}")
                return "shipped cancel rejected with 409"

            def t11() -> str:
                st, hdrs, body, _ = http_json("GET", f"{gw_url}/api/v1/orders/ord-1002/summary", headers={"X-Request-ID": "req-t11-sum"})
                assert_true(st == 200 and isinstance(body, dict), f"summary failed: {st} {body}")
                assert_true(hdrs.get("x-request-id") == "req-t11-sum" and body.get("request_id") == "req-t11-sum", f"request_id mismatch: {hdrs} {body}")
                assert_true(body.get("total_cents") == 13400, f"bad total_cents: {body}")
                items = {it["sku_id"]: it for it in body.get("items", [])}
                assert_true("SKU-KB-001" in items and "SKU-MS-002" in items, f"missing summary items: {items}")
                assert_true(items["SKU-KB-001"]["sku_name"] == "Mechanical Keyboard TKL", f"bad sku_name: {items['SKU-KB-001']}")
                assert_true(items["SKU-KB-001"]["line_total_cents"] == 8900, f"bad line_total_cents: {items['SKU-KB-001']}")
                assert_true(isinstance(items["SKU-KB-001"]["current_available_qty"], int), f"missing current_available_qty: {items['SKU-KB-001']}")
                st404, _, b404, _ = http_json("GET", f"{gw_url}/api/v1/orders/ord-missing-999/summary")
                assert_true(st404 == 404 and isinstance(b404, dict) and b404.get("code") == "ORDER_NOT_FOUND", f"expected 404 ORDER_NOT_FOUND, got {st404} {b404}")
                return "summary aggregation + 404 verified"

            def t12() -> str:
                slow_port = find_free_port()
                slow_srv = http.server.ThreadingHTTPServer(("127.0.0.1", slow_port), SlowInventoryHandler)
                slow_thread = threading.Thread(target=slow_srv.serve_forever, daemon=True)
                slow_thread.start()
                s_procs: list[subprocess.Popen[bytes]] = []
                try:
                    slow_url = f"http://127.0.0.1:{slow_port}"
                    s_ord_port = find_free_port()
                    s_gw_port = find_free_port()
                    s_ord = spawn_service(
                        bins["order"],
                        target,
                        {
                            "PORT": str(s_ord_port),
                            "SEED_FILE": str(data_dir / "orders_seed.json"),
                            "INVENTORY_BASE_URL": slow_url,
                            "UPSTREAM_TIMEOUT_MS": "350",
                        },
                    )
                    s_procs.append(s_ord)
                    wait_for_health(f"http://127.0.0.1:{s_ord_port}/health")

                    s_gw = spawn_service(
                        bins["gateway"],
                        target,
                        {
                            "PORT": str(s_gw_port),
                            "ORDER_BASE_URL": f"http://127.0.0.1:{s_ord_port}",
                            "INVENTORY_BASE_URL": slow_url,
                            "UPSTREAM_TIMEOUT_MS": "350",
                        },
                    )
                    s_procs.append(s_gw)
                    wait_for_health(f"http://127.0.0.1:{s_gw_port}/health")

                    st, _, body, elapsed = http_json(
                        "POST",
                        f"http://127.0.0.1:{s_gw_port}/api/v1/orders",
                        {"customer_id": "cust-slow", "items": [{"sku_id": "SKU-KB-001", "quantity": 1}]},
                        timeout=1.8,
                    )
                    assert_true(st == 504 and isinstance(body, dict) and body.get("code") == "UPSTREAM_TIMEOUT", f"expected 504 UPSTREAM_TIMEOUT, got {st} {body} in {elapsed:.0f}ms")
                    assert_true(elapsed < 1500.0, f"timeout took too long: {elapsed:.0f}ms")

                    # Degraded health check when downstream is unreachable
                    d_gw_port = find_free_port()
                    dead_port = find_free_port()
                    d_gw = spawn_service(
                        bins["gateway"],
                        target,
                        {
                            "PORT": str(d_gw_port),
                            "ORDER_BASE_URL": f"http://127.0.0.1:{dead_port}",
                            "INVENTORY_BASE_URL": inv_url,
                            "UPSTREAM_TIMEOUT_MS": "350",
                        },
                    )
                    s_procs.append(d_gw)
                    wait_for_health(f"http://127.0.0.1:{d_gw_port}/health")
                    hst, _, hbody, _ = http_json("GET", f"http://127.0.0.1:{d_gw_port}/health", timeout=1.8)
                    assert_true(hst == 503 and isinstance(hbody, dict) and hbody.get("status") == "degraded", f"expected 503 degraded health, got {hst} {hbody}")
                    return f"504 in {elapsed:.0f}ms + 503 degraded health"
                finally:
                    for sp in reversed(s_procs):
                        stop_process(sp)
                    slow_srv.shutdown()
                    slow_srv.server_close()

            def t13() -> str:
                latencies: list[float] = []
                for i in range(20):
                    url = f"{gw_url}/api/v1/orders/ord-1002/summary" if i % 2 == 0 else f"{gw_url}/api/v1/catalog"
                    st, _, _, ms = http_json("GET", url, timeout=2.0)
                    assert_true(st == 200, f"latency probe failed at i={i}: {st}")
                    latencies.append(ms)
                latencies.sort()
                p95_idx = max(0, math.ceil(0.95 * len(latencies)) - 1)
                p95 = latencies[p95_idx]
                assert_true(p95 < 200.0, f"P95 latency too high: {p95:.1f}ms")
                return f"p95={p95:.1f}ms max={latencies[-1]:.1f}ms"

            tests = [
                ("T01_health_and_catalog", t01),
                ("T02_seeded_orders_list_and_filter", t02),
                ("T03_seeded_order_detail_and_404", t03),
                ("T04_create_order_e2e_and_stock_deduction", t04),
                ("T05_error_mapping_and_request_id", t05),
                ("T06_idempotent_retry_sequential_and_conflict", t06),
                ("T07_concurrent_idempotent_burst", t07),
                ("T08_concurrent_oversell_protection", t08),
                ("T09_cancel_order_releases_stock_and_is_idempotent", t09),
                ("T10_cancel_shipped_order_rejected", t10),
                ("T11_order_summary_aggregation", t11),
                ("T12_upstream_timeout_and_degraded_health", t12),
                ("T13_normal_latency_check", t13),
            ]
            for tid, fn in tests:
                record(tid, fn)
        finally:
            for p in reversed(procs):
                stop_process(p)
    return results


def main() -> int:
    parser = argparse.ArgumentParser(description="Black-box verifier for OrderHub Go microservices.")
    parser.add_argument("--target", required=True, help="Path to target workspace directory")
    parser.add_argument("--json-out", default="", help="Optional path to write JSON report")
    parser.add_argument("--go-bin", default=shutil.which("go") or "go", help="Path to go executable")
    args = parser.parse_args()

    target = Path(args.target).resolve()
    if not (target / "go.mod").is_file():
        print(f"ERROR: go.mod not found in {target}", file=sys.stderr)
        return 2

    try:
        results = run_suite(target, args.go_bin)
    except Exception as exc:  # noqa: BLE001
        print(f"FATAL: {exc}", file=sys.stderr)
        return 2

    passed = sum(1 for r in results if r.passed)
    total = len(results)
    print(f"Target: {target}")
    print(f"{'TEST ID':<50} {'STATUS':<6} {'MS':>7}  DETAIL")
    print("-" * 110)
    for r in results:
        mark = "PASS" if r.passed else "FAIL"
        print(f"{r.test_id:<50} {mark:<6} {r.duration_ms:>7.1f}  {r.detail}")
    print("-" * 110)
    print(f"SUMMARY: {passed}/{total} passed")

    if args.json_out:
        out = {
            "target": str(target),
            "passed": passed,
            "total": total,
            "results": [asdict(r) for r in results],
        }
        Path(args.json_out).write_text(json.dumps(out, indent=2, ensure_ascii=False), encoding="utf-8")

    return 0 if passed == total else 1


if __name__ == "__main__":
    raise SystemExit(main())
