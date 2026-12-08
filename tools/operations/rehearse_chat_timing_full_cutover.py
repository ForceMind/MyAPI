"""Rehearse the original beta.79 Full and Chat timing bundles on Actions."""
import contextlib
import http.client
import http.server
import json
import os
from pathlib import Path
import secrets
import select
import socket
import sqlite3
import subprocess
import sys
import threading
import time

from rehearse_beta69_sqlite_cutover import (
    Bundle, OPTIONS, check_database, check_runtime_options, check_wal_backup,
    create_container, cutover, verify_image,
)
from rehearse_beta79_full_cutover import (
    CANDIDATE as BASELINE, download_bundle, require_unused_database,
)

TIMING = Bundle(
    version="chat-timing",
    artifact=16129940536,
    build_record=16128553408,
    run="47973294608",
    source="c9eca09c56188cdcce7c2d81762ec1ce5a1647ac",
    tree="abac8f191679ebe98cdb59cb8f068606df9082ff",
    zip_hash="939c113daccca1bcb363d748c77b400ac7a9010ec386d8431b8591d3955cebd1",
    record_hash="917769d1d915628527816be6bd3b9212793b3432d8651d27ed12c24acd65faa5",
    bundle_manifest_hash="54d258d54d95d74bb84d05c3a7777432ea693c5864fa73c7809e51d181221448",
    buildx_manifest="sha256:07181253a93688698a4eff2bf2ad6e4369073d16d23da1df7fe8f154f17f3cae",
    config="sha256:639f4873efd5867597881ea89965d76846b3132f1b903ad01f0e24c607f3b09a",
)
BASELINE_OCI = "sha256:166acb1a053cb309cdc240c9267c10fbf08b081cfa96c0424cf27871d3b5ff14"
VERSION = "0.2.0-beta.79"
STREAM_MODEL = "cutover-stream-model"
STREAM_PORT = 19090
STREAM_TOKEN = "cutoverfixturetokennotacredential"


def rehearse(root, old_id, new_id):
    live = root / "live"
    live.mkdir()
    database = live / "my-api.db"
    backup = root / "precutover.db"
    session_secret = secrets.token_hex(32)
    expected = cutover.expected_accounting(True)
    with create_container(old_id, live, session_secret) as seed:
        cutover.start_and_read_status(seed, VERSION)
        ids = cutover.seed_account(database)
        with contextlib.closing(sqlite3.connect(database)) as connection, connection:
            assert connection.execute("PRAGMA journal_mode").fetchone() == ("wal",)
            connection.executemany("INSERT INTO options(key, value) VALUES (?, ?)", OPTIONS.items())
        cutover.record_charge(database, ids, cutover.OLD_CHARGE, 17)
        cutover.docker("stop", "--time", "30", seed)
        assert cutover.docker_state(seed)["ExitCode"] == 0
    with create_container(old_id, live, session_secret) as old, create_container(new_id, live, session_secret) as new:
        cutover.start_and_read_status(old, VERSION)
        check_runtime_options(old, old_id)
        cutover.assert_unstarted(new)
        options = check_database(database, cutover.expected_accounting(False))
        cutover.record_charge(database, ids, cutover.LATE_CHARGE, 29)
        stopped_at = time.monotonic()
        cutover.docker("stop", "--time", "30", old)
        state = cutover.docker_state(old)
        assert state["Status"] == "exited" and state["ExitCode"] == 0
        require_unused_database(database)
        cutover.pass_cutover_gate(database, backup, expected)
        check_database(database, expected, options)
        check_database(backup, expected, options)
        require_unused_database(database)
        require_unused_database(backup)
        cutover.assert_unstarted(new)
        cutover.start_and_read_status(new, VERSION)
        elapsed = round(time.monotonic() - stopped_at, 3)
        check_runtime_options(new, new_id)
        assert not cutover.docker_state(old)["Running"]
        check_database(database, expected, options)
        wal_backup = root / "candidate-wal.db"
        check_wal_backup(database, wal_backup, expected, options)
        for path in (database, backup, wal_backup):
            with cutover.read_database(path) as connection:
                assert connection.execute("PRAGMA foreign_key_check").fetchall() == []
    return {"stop_to_healthy_seconds": elapsed, "accounting": expected["totals"],
            "late_charge_occurrences_per_database": 1, "options_preserved": len(options),
            "sqlite_checks": ["original", "offline_backup", "upgraded", "wal_backup"]}



class FixtureIngress(http.server.ThreadingHTTPServer):
    """Request-level admission and ownership for the isolated rehearsal."""

    def __init__(self):
        self.drained = threading.Condition()
        self.accepting = True
        self.active = 0
        super().__init__(("127.0.0.1", 0), FixtureIngressHandler)

    def set_admission(self, accepting):
        with self.drained:
            self.accepting = accepting
            return self.active

    def wait_until_drained(self, seconds):
        with self.drained:
            return self.drained.wait_for(lambda: self.active == 0, timeout=seconds)


class FixtureIngressHandler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        pass

    def do_GET(self):
        self.forward()

    def do_POST(self):
        self.forward()

    def forward(self):
        with self.server.drained:
            admitted = self.server.accepting
            if admitted:
                self.server.active += 1
        if not admitted:
            self.send_response(503)
            self.send_header("Retry-After", "1")
            self.send_header("Content-Length", "0")
            self.send_header("Connection", "close")
            self.end_headers()
            return

        backend = http.client.HTTPConnection("127.0.0.1", 3000, timeout=140)
        try:
            body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            headers = {key: self.headers[key] for key in ("Authorization", "Content-Type") if key in self.headers}
            backend.request(self.command, self.path, body, headers)
            with backend.getresponse() as response:
                self.send_response(response.status)
                for key in ("Content-Type", "X-Oneapi-Request-Id"):
                    if key in response.headers:
                        self.send_header(key, response.headers[key])
                if self.command == "GET":
                    payload = response.read()
                    self.send_header("Content-Length", str(len(payload)))
                    self.end_headers()
                    self.wfile.write(payload)
                else:
                    self.send_header("Connection", "close")
                    self.end_headers()
                    for line in response:
                        self.wfile.write(line)
                        self.wfile.flush()
        finally:
            backend.close()
            with self.server.drained:
                self.server.active -= 1
                self.server.drained.notify_all()


def isolated_stream(mode="after_signal"):
    assert {name for _, name in socket.if_nameindex()} == {"lo"}, "Fixture requires an isolated loopback"
    release = threading.Event()
    calls = []
    first_upstream_at = None

    class Upstream(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def do_POST(self):
            nonlocal first_upstream_at
            calls.append(self.path)
            request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if self.path != "/v1/chat/completions" or request["model"] != STREAM_MODEL or request.get("stream") is not True:
                self.send_error(400)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            first_upstream_at = time.time_ns() // 1_000_000
            for text in ("fixture-first-delta", "fixture-second-delta"):
                self.send_frame([{"index": 0, "delta": {"content": text}, "finish_reason": None}])
            self.wfile.flush()
            if release.wait(145):
                self.send_frame([{"index": 0, "delta": {}, "finish_reason": "stop"}])
                self.send_frame([], usage={"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15})
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()

        def send_frame(self, choices, **extra):
            payload = {"id": "chatcmpl-cutover-fixture", "object": "chat.completion.chunk", "created": 1,
                       "model": STREAM_MODEL, "choices": choices, **extra}
            self.wfile.write(b"data: " + json.dumps(payload).encode() + b"\n\n")

    with contextlib.ExitStack() as stack:
        upstream = stack.enter_context(http.server.ThreadingHTTPServer(("127.0.0.1", STREAM_PORT), Upstream))
        threading.Thread(target=upstream.serve_forever, daemon=True).start()
        stack.callback(upstream.shutdown)
        port = 3000
        if mode == "before_signal":
            ingress = stack.enter_context(FixtureIngress())
            threading.Thread(target=ingress.serve_forever, daemon=True).start()
            stack.callback(ingress.shutdown)
            port = ingress.server_port
            probe = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
            stack.callback(probe.close)
            probe.request("GET", "/api/status")
            with probe.getresponse() as health:
                assert health.status == 200 and json.loads(health.read())["success"] is True
            assert ingress.wait_until_drained(8)
            keep_alive = probe.sock
            assert keep_alive is not None
        client = http.client.HTTPConnection("127.0.0.1", port, timeout=140)
        payload = json.dumps({
            "model": STREAM_MODEL, "messages": [{"role": "user", "content": "fixture input"}],
            "stream": True, "stream_options": {"include_usage": True}, "max_tokens": 8,
        })
        headers = {"Authorization": "Bearer " + STREAM_TOKEN, "Content-Type": "application/json"}
        try:
            client.request("POST", "/v1/chat/completions", payload, headers)
            with client.getresponse() as response:
                assert response.status == 200, f"Fixture relay returned HTTP {response.status}"
                assert response.headers["Content-Type"].startswith("text/event-stream")
                request_id = response.headers["X-Oneapi-Request-Id"]
                assert request_id and any(b"fixture-first-delta" in line for line in response)
                print(json.dumps({"event": "first_delta", "request_id": request_id,
                                  "upstream_at": first_upstream_at, "client_at": time.time_ns() // 1_000_000}), flush=True)
                if mode == "before_signal":
                    assert sys.stdin.readline().strip() == "close_gate"
                    assert ingress.set_admission(False) == 1
                    probe.request("POST", "/v1/chat/completions", payload, headers)
                    assert probe.sock is keep_alive, "Pre-drain probe must reuse an established connection"
                    with probe.getresponse() as rejected:
                        assert rejected.status == 503 and rejected.headers["Retry-After"] == "1"
                        rejected.read()
                    assert len(calls) == 1
                    print(json.dumps({"event": "gate_closed"}), flush=True)
                    action = sys.stdin.readline().strip()
                    if action == "expire":
                        assert not ingress.wait_until_drained(1)
                        assert ingress.set_admission(True) == 1
                        probe.request("GET", "/api/status")
                        with probe.getresponse() as health:
                            assert health.status == 200 and json.loads(health.read())["success"] is True
                        print(json.dumps({"event": "admission_restored"}), flush=True)
                        action = sys.stdin.readline().strip()
                else:
                    action = sys.stdin.readline().strip()
                    if mode == "after_signal":
                        assert action == "check_listener"
                        limit = time.monotonic() + 10
                        while True:
                            try:
                                with socket.create_connection(("127.0.0.1", 3000), timeout=1):
                                    pass
                            except ConnectionRefusedError:
                                break
                            assert time.monotonic() < limit, "Listener still accepts connections after SIGTERM"
                            time.sleep(0.05)
                        print(json.dumps({"event": "listener_closed"}), flush=True)
                        action = sys.stdin.readline().strip()
                assert action in {"release", "hold"}
                if action == "release":
                    release.set()
                done = False
                closed_cleanly = False
                try:
                    for line in response:
                        done |= line.strip() == b"data: [DONE]"
                    closed_cleanly = True
                except (http.client.IncompleteRead, ConnectionResetError):
                    pass
                if mode == "before_signal":
                    assert ingress.wait_until_drained(8)
                print(json.dumps({"event": "stream_closed", "done": done, "clean_eof": closed_cleanly,
                                  "upstream_calls": len(calls)}), flush=True)
        finally:
            release.set()
            client.close()


def read_worker_event(worker, expected_event, timeout):
    ready, _, _ = select.select([worker.stdout], [], [], timeout)
    assert ready, f"Timed out waiting for {expected_event}"
    line = worker.stdout.readline()
    assert line, f"Fixture worker exited before {expected_event}"
    event = json.loads(line)
    assert event.pop("event") == expected_event
    return event


def wait_for_clean_shutdown(instance):
    cutover.docker("wait", instance)
    state = cutover.docker_state(instance)
    assert state["Status"] == "exited" and state["ExitCode"] == 0 and not state["OOMKilled"]
    logs = subprocess.run(
        ["docker", "logs", instance], check=True, timeout=15, text=True,
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
    ).stdout
    if "server forced to shutdown: context deadline exceeded" in logs:
        raise cutover.GateFailure("application_shutdown_timeout")
    assert "server forced to shutdown:" not in logs and "server exited" in logs


def start_worker(instance, mode):
    pid = cutover.docker_state(instance)["Pid"]
    assert pid > 1
    command = [
        "sudo", "-n", "nsenter", "--target", str(pid), "--net",
        "--setuid", str(os.getuid()), "--setgid", str(os.getgid()), "--",
        sys.executable, "-u", "-B", str(Path(__file__).resolve()), "--stream-worker", mode,
    ]
    return subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, bufsize=1)


def tell_worker(worker, command):
    worker.stdin.write(command + "\n")
    worker.stdin.flush()


def verify_candidate_timing(instance):
    with start_worker(instance, "candidate") as worker:
        try:
            first = read_worker_event(worker, "first_delta", 20)
            tell_worker(worker, "release")
            stream = read_worker_event(worker, "stream_closed", 15)
            assert stream == {"done": True, "clean_eof": True, "upstream_calls": 1}
            assert worker.wait(timeout=8) == 0
        finally:
            if worker.poll() is None:
                worker.terminate()
                worker.wait(timeout=8)
    request_id = first["request_id"]
    prefix = f" | {request_id} | "
    deadline = time.monotonic() + 8
    while True:
        logs = subprocess.run(
            ["docker", "logs", instance], check=True, timeout=15, text=True,
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        ).stdout
        correlated = [line.split(prefix, 1)[1] for line in logs.splitlines() if prefix in line]
        phase_lines = [line for line in correlated if line.startswith("chat_pre_dispatch_timing ")]
        output_lines = [line for line in correlated if line.startswith("chat_first_output_timing ")]
        if phase_lines and output_lines:
            break
        assert time.monotonic() < deadline, "Candidate did not emit both timing records for the request"
        time.sleep(0.1)
    assert len(phase_lines) == len(output_lines) == 1
    assert all(secret not in line for secret in (STREAM_TOKEN, "fixture input", "fixture-first-delta")
               for line in phase_lines + output_lines)
    phase, output = (dict(field.split("=", 1) for field in line.split()[1:]) for line in (phase_lines[0], output_lines[0]))
    assert phase["route"] == output["route"] == "/v1/chat/completions"
    assert phase["stream"] == "true" and phase["last_phase"] == "upstream_headers"
    assert output["first_output_event"] == "text"
    assert phase["ingress_at_unix_ms"] == output["ingress_at_unix_ms"]
    ingress = int(phase["ingress_at_unix_ms"])
    dispatch = int(phase["first_generation_http_at_unix_ms"])
    headers = int(phase["first_generation_headers_at_unix_ms"])
    written = int(output["first_output_at_unix_ms"])
    assert ingress <= dispatch <= headers <= written
    # The server timestamps immediately after flushing. A client on the same
    # runner can wake before the writer goroutine records that timestamp.
    assert dispatch <= first["upstream_at"] <= min(written, first["client_at"])
    assert headers <= first["client_at"]
    assert written <= int(phase["request_end_at_unix_ms"])
    stages = ("authentication", "rate_limit", "routing", "validation", "token_estimate", "pricing",
              "preconsume", "attempt_preparation", "conversion", "dispatch_admission")
    assert all(int(phase[name + "_ms"]) >= 0 for name in stages)
    assert int(phase["pre_dispatch_elapsed_ms"]) >= 0
    return request_id, {
        "request_id_matched": True, "stages_verified": stages,
        "pre_dispatch_ms": int(phase["pre_dispatch_elapsed_ms"]),
        "dispatch_to_headers_ms": headers - dispatch,
        "dispatch_to_fake_first_frame_ms": first["upstream_at"] - dispatch,
        "fixture_client_at_minus_flush_recorded_at_ms": first["client_at"] - written,
    }


def rehearse_active_stream(root, old_id, new_id, hold_open, before_signal=False):
    live = root / "live"
    live.mkdir(parents=True)
    database = live / "my-api.db"
    backup = root / "offline.db"
    session_secret = secrets.token_hex(32)
    with create_container(old_id, live, session_secret) as seed:
        cutover.start_and_read_status(seed, VERSION)
        user, token, channel = cutover.seed_account(database)
        with contextlib.closing(sqlite3.connect(database)) as connection, connection:
            ratio = json.dumps({STREAM_MODEL: 1})
            options = dict(OPTIONS, ModelRatio=ratio, CompletionRatio=ratio, GroupRatio='{"default":1}',
                           GroupGroupRatio="{}", LogConsumeEnabled="true")
            connection.executemany("INSERT INTO options(key, value) VALUES (?, ?)", options.items())
            connection.execute("UPDATE tokens SET key = ?, expired_time = -1 WHERE id = ?", (STREAM_TOKEN, token))
            connection.execute("UPDATE channels SET type = 1, status = 1, base_url = ?, models = ? WHERE id = ?",
                               (f"http://127.0.0.1:{STREAM_PORT}", STREAM_MODEL, channel))
            connection.execute('INSERT INTO abilities("group", model, channel_id, enabled) VALUES (?, ?, ?, 1)',
                               ("default", STREAM_MODEL, channel))
        cutover.record_charge(database, (user, token, channel), cutover.OLD_CHARGE, 17)
        cutover.docker("stop", "--time", "30", seed)
        assert cutover.docker_state(seed)["ExitCode"] == 0

    with create_container(old_id, live, session_secret) as old, create_container(
        new_id, live, session_secret, chat_timing=before_signal and not hold_open,
    ) as new:
        cutover.start_and_read_status(old, VERSION)
        options = check_database(database, cutover.expected_accounting(False))
        cutover.assert_unstarted(new)
        pid = cutover.docker_state(old)["Pid"]
        mode = "before_signal" if before_signal else "after_signal"
        with start_worker(old, mode) as worker:
            try:
                request_id = read_worker_event(worker, "first_delta", 20)["request_id"]
                held = cutover.accounting_snapshot(database)
                assert held["logs"] == [(cutover.OLD_CHARGE, 17)], "The held stream already has a terminal consume log"
                if before_signal:
                    tell_worker(worker, "close_gate")
                    read_worker_event(worker, "gate_closed", 15)
                    assert cutover.docker_state(old)["Pid"] == pid
                    if hold_open:
                        tell_worker(worker, "expire")
                        read_worker_event(worker, "admission_restored", 15)
                        assert cutover.docker_state(old)["Pid"] == pid
                        assert cutover.docker_state(old)["Running"]
                        cutover.assert_unstarted(new)
                    tell_worker(worker, "release")
                    stream = read_worker_event(worker, "stream_closed", 15)
                    assert stream == {"done": True, "clean_eof": True, "upstream_calls": 1}
                    shutdown = "pre_drain_deadline" if hold_open else "clean"
                    if not hold_open:
                        cutover.docker("kill", "--signal=TERM", old)
                        wait_for_clean_shutdown(old)
                else:
                    cutover.docker("kill", "--signal=TERM", old)
                    tell_worker(worker, "check_listener")
                    read_worker_event(worker, "listener_closed", 15)
                    assert cutover.docker_state(old)["Running"], "Old process exited while the stream was held"
                    tell_worker(worker, "hold" if hold_open else "release")
                    try:
                        wait_for_clean_shutdown(old)
                    except cutover.GateFailure as error:
                        assert hold_open and str(error) == "application_shutdown_timeout"
                        shutdown = str(error)
                    else:
                        assert not hold_open, "A held stream did not fail the shutdown gate"
                        shutdown = "clean"
                    stream = read_worker_event(worker, "stream_closed", 8)
                    assert stream["upstream_calls"] == 1 and stream["done"] == (not hold_open)
                    if not hold_open:
                        assert stream["clean_eof"], "Completed stream was truncated"
                assert worker.wait(timeout=8) == 0
            finally:
                if worker.poll() is None:
                    worker.terminate()
                    worker.wait(timeout=8)

        if hold_open and not before_signal:
            expected = held  # Includes any pre-consume actually persisted before termination.
        else:
            expected = cutover.expected_accounting(False)
            expected["logs"].append((request_id, 15))
            expected.update(totals=(2, 32), user=[(968, 32, 2)], token=[(968, 32)], channel=[(32,)])
        if before_signal and hold_open:
            assert cutover.docker_state(old)["Pid"] == pid
            cutover.assert_unstarted(new)
            check_database(database, expected, options)
            cutover.create_backup(database, backup)
            check_database(backup, expected, options)
            for path in (database, backup):
                with cutover.read_database(path) as connection:
                    assert connection.execute("PRAGMA foreign_key_check").fetchall() == []
            return {"shutdown": shutdown, "old_process_kept_running": True, "admission_restored": True,
                    "client_received_done": True, "candidate_started": False, "upstream_calls": 1,
                    "charged_rows_and_quota": expected["totals"], "original_and_backup_sqlite_integrity": "ok",
                    "foreign_key_violations": 0}
        require_unused_database(database)
        cutover.pass_cutover_gate(database, backup, expected)
        check_database(database, expected, options)
        check_database(backup, expected, options)
        require_unused_database(database)
        require_unused_database(backup)
        cutover.assert_unstarted(new)
        timing = None
        if shutdown == "clean":
            cutover.start_and_read_status(new, VERSION)
            check_runtime_options(new, new_id)
            check_database(database, expected, options)
            if before_signal:
                timed_request, timing = verify_candidate_timing(new)
                assert timed_request != request_id
                expected["logs"].append((timed_request, 15))
                expected.update(totals=(3, 47), user=[(953, 47, 3)], token=[(953, 47)], channel=[(47,)])
                check_database(database, expected, options)
        assert cutover.docker_state(new)["Running"] == (not hold_open)
        return {"shutdown": shutdown, "client_received_done": stream["done"], "upstream_calls": 1,
                "candidate_started": not hold_open, "charged_rows_and_quota": expected["totals"],
                "original_and_backup_sqlite_integrity": "ok", "foreign_key_violations": 0,
                **({"candidate_timing": timing, "rejected_new_request_before_sigterm": True} if timing else {})}


def main():
    assert os.environ["GITHUB_ACTIONS"] == "true"
    assert os.environ["GITHUB_REPOSITORY"] == "ForceMind/MyAPI"
    assert os.environ["GITHUB_REF"] == "refs/heads/dev"
    root = Path(os.environ["RUNNER_TEMP"]) / "chat-timing-cutover"
    root.mkdir(mode=0o700)
    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    driver = dict(info["DriverStatus"]).get("driver-type")
    assert (info["OSType"], info["Architecture"], info["Driver"], driver, info["CgroupVersion"]) == (
        "linux", "x86_64", "overlayfs", "io.containerd.snapshotter.v1", "2",
    )
    for bundle in (BASELINE, TIMING):
        download_bundle(root, bundle, bundle.source, ".github/workflows/docker-smoke.yml", "workflow_dispatch")
    os.environ.pop("GH_TOKEN", None)
    old, new = (verify_image(root, bundle) for bundle in (BASELINE, TIMING))
    old_id, new_id = (image["archive_oci_manifest_and_loaded_image_id"] for image in (old, new))
    assert old_id == BASELINE_OCI and new_id != old_id
    report = {"production_touched": False, "real_model_requests": 0, "previous": old, "candidate": new,
              "workflow_sha": os.environ["GITHUB_SHA"], "storage_driver": driver,
              **rehearse(root, old_id, new_id),
              "active_stream_completed": rehearse_active_stream(root / "completed", old_id, new_id, False),
              "active_stream_timed_out": rehearse_active_stream(root / "timed-out", old_id, new_id, True),
              "pre_drain_completed": rehearse_active_stream(root / "drained", old_id, new_id, False, True),
              "pre_drain_aborted": rehearse_active_stream(root / "aborted", old_id, new_id, True, True)}
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "--stream-worker":
        assert sys.argv[2] in {"before_signal", "after_signal", "candidate"}
        isolated_stream(sys.argv[2])
    else:
        main()
