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
    artifact=16036932634,
    build_record=16036539512,
    run="47768778568",
    source="048b60180f1739fbbf913afec805ece66ed62810",
    tree="cb1272c369b1adb11a1972feb840f608b289c7c1",
    zip_hash="161724baacae8ff1cf4cb8b228cac16bc0b7547c18fb71bb9e0ecfd75b8d2838",
    record_hash="eed133f1714754581da5fbe83eaefc89bc173246b109d9220ebe3a09850bb14d",
    bundle_manifest_hash="baf638de4259ef7c7df933bcdff084b1aa25d17063ddc8c31278b3b69ddc266c",
    buildx_manifest="sha256:0e456b424337160603a889607384d3e25ed3caab915eae3d2b37e1494819dbc9",
    config="sha256:f2e65da9a77d480fa5162b47a77e5103d6e2ab1d0f2ef6613eaafc83bbb68f81",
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



def isolated_stream():
    assert {name for _, name in socket.if_nameindex()} == {"lo"}, "Fixture requires an isolated loopback"
    release = threading.Event()
    calls = []

    class Upstream(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def do_POST(self):
            calls.append(self.path)
            request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if self.path != "/v1/chat/completions" or request["model"] != STREAM_MODEL or request.get("stream") is not True:
                self.send_error(400)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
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

    with http.server.ThreadingHTTPServer(("127.0.0.1", STREAM_PORT), Upstream) as upstream:
        threading.Thread(target=upstream.serve_forever, daemon=True).start()
        client = http.client.HTTPConnection("127.0.0.1", 3000, timeout=140)
        try:
            client.request("POST", "/v1/chat/completions", json.dumps({
                "model": STREAM_MODEL, "messages": [{"role": "user", "content": "fixture input"}],
                "stream": True, "stream_options": {"include_usage": True}, "max_tokens": 8,
            }), {"Authorization": "Bearer " + STREAM_TOKEN, "Content-Type": "application/json"})
            with client.getresponse() as response:
                assert response.status == 200, f"Fixture relay returned HTTP {response.status}"
                assert response.headers["Content-Type"].startswith("text/event-stream")
                request_id = response.headers["X-Oneapi-Request-Id"]
                assert request_id and any(b"fixture-first-delta" in line for line in response)
                print(json.dumps({"event": "first_delta", "request_id": request_id}), flush=True)
                assert sys.stdin.readline().strip() == "check_listener"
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
                print(json.dumps({"event": "stream_closed", "done": done, "clean_eof": closed_cleanly,
                                  "upstream_calls": len(calls)}), flush=True)
        finally:
            release.set()
            client.close()
            upstream.shutdown()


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


def rehearse_active_stream(root, old_id, new_id, hold_open):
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

    with create_container(old_id, live, session_secret) as old, create_container(new_id, live, session_secret) as new:
        cutover.start_and_read_status(old, VERSION)
        options = check_database(database, cutover.expected_accounting(False))
        cutover.assert_unstarted(new)
        pid = cutover.docker_state(old)["Pid"]
        assert pid > 1
        command = [
            "sudo", "-n", "nsenter", "--target", str(pid), "--net",
            "--setuid", str(os.getuid()), "--setgid", str(os.getgid()), "--",
            sys.executable, "-u", "-B", str(Path(__file__).resolve()), "--stream-worker",
        ]
        with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, bufsize=1) as worker:
            try:
                request_id = read_worker_event(worker, "first_delta", 20)["request_id"]
                held = cutover.accounting_snapshot(database)
                assert held["logs"] == [(cutover.OLD_CHARGE, 17)], "The held stream already has a terminal consume log"
                cutover.docker("kill", "--signal=TERM", old)
                worker.stdin.write("check_listener\n")
                worker.stdin.flush()
                read_worker_event(worker, "listener_closed", 15)
                assert cutover.docker_state(old)["Running"], "Old process exited while the stream was held"
                worker.stdin.write("hold\n" if hold_open else "release\n")
                worker.stdin.flush()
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

        require_unused_database(database)
        if hold_open:
            expected = held  # Includes any pre-consume actually persisted before termination.
        else:
            expected = cutover.expected_accounting(False)
            expected["logs"].append((request_id, 15))
            expected.update(totals=(2, 32), user=[(968, 32, 2)], token=[(968, 32)], channel=[(32,)])
        cutover.pass_cutover_gate(database, backup, expected)
        check_database(database, expected, options)
        check_database(backup, expected, options)
        require_unused_database(database)
        require_unused_database(backup)
        cutover.assert_unstarted(new)
        if shutdown == "clean":
            cutover.start_and_read_status(new, VERSION)
            check_runtime_options(new, new_id)
            check_database(database, expected, options)
        assert cutover.docker_state(new)["Running"] == (not hold_open)
        return {"shutdown": shutdown, "client_received_done": stream["done"], "upstream_calls": 1,
                "candidate_started": not hold_open, "charged_rows_and_quota": expected["totals"],
                "original_and_backup_sqlite_integrity": "ok", "foreign_key_violations": 0}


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
              "active_stream_timed_out": rehearse_active_stream(root / "timed-out", old_id, new_id, True)}
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    if sys.argv[1:] == ["--stream-worker"]:
        isolated_stream()
    else:
        main()
