import json
import os
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import unittest
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


SCRIPT = Path(__file__).with_name("sync_codex_channels.py")
GROUP = 7
CHANNEL = 42
ADMIN_KEY = "adm_sc_fake_admin_key"
SOURCE_KEY = "fake_export_key"
FIRST_EXPIRY = "2040-05-01T10:00:00Z"
SECOND_EXPIRY = "2040-05-01T11:00:00Z"


class FakeGateways:
    def __init__(self):
        self.export = {
            "channel_id": CHANNEL, "enabled": True, "account_id": "fake-codex-account",
            "access_token": "fake-access-v1", "expires_at": FIRST_EXPIRY,
            "version": "v1", "model_mapping": {"test-model": "test-upstream-model"},
        }
        self.rows = {}
        self.writes = []
        self.source_reads = []
        self.lose_create_reply = False
        self.fail_create = False
        self.fail_update = False
        self.redirect_export = None

    def token(self, version, expiry):
        self.export.update(version=version, access_token=f"fake-access-{version}", expires_at=expiry)


@contextmanager
def serve(gateways, source, socket_path=None):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, format, *args):
            pass

        def reply(self, payload, status=200):
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps(payload).encode())

        def ok(self, data):
            self.reply({"code": 0, "data": data})

        def fail(self, status):
            self.reply({"message": "fake-remote-sensitive-detail"}, status)

        def payload(self):
            return json.loads(self.rfile.read(int(self.headers["Content-Length"])))

        def authorized(self):
            if source:
                return self.headers.get("Authorization") == f"Bearer {SOURCE_KEY}"
            return self.headers.get("x-api-key") == ADMIN_KEY

        def do_GET(self):
            if not self.authorized():
                return self.fail(401)
            if source:
                gateways.source_reads.append(self.path)
                if gateways.redirect_export:
                    self.send_response(302)
                    self.send_header("Location", gateways.redirect_export)
                    self.end_headers()
                    return
                if self.path != f"/api/internal/codex-sync/channels/{CHANNEL}":
                    return self.fail(404)
                return self.reply({"success": True, "data": gateways.export})
            parsed = urlsplit(self.path)
            if parsed.path == "/api/v1/admin/accounts":
                filters = parse_qs(parsed.query)
                matching = [
                    row for row in gateways.rows.values()
                    if filters["search"][0] in row["name"] and int(filters["group"][0]) in row["group_ids"]
                ]
                return self.ok({"items": matching, "pages": int(bool(matching))})
            account_id = int(parsed.path.rsplit("/", 1)[-1])
            row = gateways.rows.get(account_id)
            if row is None:
                return self.fail(404)
            return self.ok({**row, "credentials": {"model_mapping": row["credentials"]["model_mapping"]}})

        def do_POST(self):
            if source or not self.authorized():
                return self.fail(401)
            data = self.payload()
            gateways.writes.append(("POST", self.path, data))
            if self.path.endswith("/schedulable"):
                account_id = int(self.path.split("/")[-2])
                gateways.rows[account_id]["schedulable"] = data["schedulable"]
                return self.ok({"id": account_id})
            if gateways.fail_create:
                return self.fail(503)
            account_id = len(gateways.rows) + 501
            gateways.rows[account_id] = {"id": account_id, "status": "active", "schedulable": True, **data}
            if gateways.lose_create_reply:
                return self.fail(502)
            return self.ok({"id": account_id})

        def do_PUT(self):
            if source or not self.authorized():
                return self.fail(401)
            data = self.payload()
            gateways.writes.append(("PUT", self.path, data))
            if gateways.fail_update:
                return self.fail(503)
            account_id = int(self.path.rsplit("/", 1)[-1])
            row = gateways.rows[account_id]
            row["credentials"].update(data.pop("credentials"))
            row.update(data)
            return self.ok({"id": account_id})

    if socket_path is None:
        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        origin = f"http://127.0.0.1:{server.server_port}"
    else:
        server = socketserver.ThreadingUnixStreamServer(str(socket_path), Handler)
        origin = str(socket_path)
    worker = threading.Thread(target=server.serve_forever, daemon=True)
    worker.start()
    try:
        yield origin
    finally:
        server.shutdown()
        server.server_close()
        worker.join()


class SyncTest(unittest.TestCase):
    def setUp(self):
        self.fake = FakeGateways()
        source = self.enterContext(serve(self.fake, source=True))
        target = self.enterContext(serve(self.fake, source=False))
        root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.target = target
        self.config = root / "config.json"
        self.state = root / "state.json"
        self.config.write_text(json.dumps({
            "source_url": source, "target_url": target, "source_name": "myapi-test",
            "target_group_id": GROUP, "channel_ids": [CHANNEL],
        }), encoding="utf-8")
        self.env = {
            **os.environ, "MYAPI_CODEX_SYNC_TOKEN": SOURCE_KEY,
            "SUB2API_CODEX_SYNC_ADMIN_KEY": ADMIN_KEY,
        }

    def sync(self, expected=0):
        run = subprocess.run(
            [sys.executable, str(SCRIPT), "--config", str(self.config), "--state", str(self.state)],
            env=self.env, text=True, capture_output=True, check=False, timeout=10,
        )
        output = run.stdout + run.stderr
        stored = self.state.read_text(encoding="utf-8") if self.state.exists() else ""
        for secret in (ADMIN_KEY, SOURCE_KEY, "fake-access-", "fake-remote-sensitive-detail", "fake-refresh-secret"):
            self.assertNotIn(secret, output)
            self.assertNotIn(secret, stored)
        self.assertEqual(run.returncode, expected, output)
        return output

    def test_create_then_rotate_same_account_noop_and_retry_update(self):
        self.assertIn("created", self.sync())
        self.assertIn("already synchronized", self.sync())
        self.assertEqual(len(self.fake.writes), 1)

        self.fake.token("v2", SECOND_EXPIRY)
        self.fake.fail_update = True
        self.sync(expected=1)
        self.assertEqual(self.fake.rows[501]["credentials"]["access_token"], "fake-access-v1")

        self.fake.fail_update = False
        self.assertIn("updated", self.sync())
        row = self.fake.rows[501]
        self.assertEqual(list(self.fake.rows), [501])
        self.assertEqual(row["credentials"]["access_token"], "fake-access-v2")
        self.assertEqual(row["credentials"]["expires_at"], row["expires_at"])
        self.assertTrue(row["auto_pause_on_expired"])
        self.assertEqual(row["credentials"]["model_mapping"], self.fake.export["model_mapping"])
        self.assertEqual(self.fake.writes[-1][:2], ("PUT", "/api/v1/admin/accounts/501"))
        self.assertNotIn("refresh_token", row["credentials"])
        self.assertTrue(all(req.endswith(f"/{CHANNEL}") for req in self.fake.source_reads))

    def test_create_response_lost_reuses_found_account(self):
        self.fake.lose_create_reply = True
        self.sync(expected=1)
        self.assertIn("updated", self.sync())
        self.assertEqual(list(self.fake.rows), [501])
        self.assertEqual([action for action, _, _ in self.fake.writes], ["POST", "PUT"])

    def test_unconfirmed_create_does_not_try_second_create(self):
        self.fake.fail_create = True
        self.sync(expected=1)
        self.assertIn("previous create is unconfirmed", self.sync(expected=1))
        self.assertEqual(len(self.fake.writes), 1)

    def test_reject_stale_expired_identity_change_and_secret_fields(self):
        self.fake.token("v2", SECOND_EXPIRY)
        self.sync()
        self.fake.token("v1", FIRST_EXPIRY)
        self.assertIn("roll back", self.sync(expected=1))
        self.fake.token("expired", "2020-01-01T00:00:00Z")
        self.assertIn("has expired", self.sync(expected=1))
        self.fake.token("v3", SECOND_EXPIRY)
        self.fake.export["account_id"] = "another-account"
        self.assertIn("changed its Codex account identity", self.sync(expected=1))
        self.fake.export["refresh_token"] = "fake-refresh-secret"
        self.assertIn("unexpected fields", self.sync(expected=1))
        self.assertEqual(len(self.fake.writes), 1)

    def test_disabled_pauses_but_rotation_does_not_override_manual_stop(self):
        self.sync()
        snapshot = self.fake.export.copy()
        self.fake.export = {"channel_id": CHANNEL, "enabled": False}
        self.assertIn("disabled at source", self.sync())
        self.assertFalse(self.fake.rows[501]["schedulable"])

        self.fake.export = snapshot
        self.fake.token("v2", SECOND_EXPIRY)
        self.assertIn("existing scheduling status preserved", self.sync())
        self.assertFalse(self.fake.rows[501]["schedulable"])
        self.assertNotIn("schedulable", self.fake.writes[-1][2])

    def test_refuses_target_moved_to_another_group(self):
        self.sync()
        self.fake.rows[501]["group_ids"] = [8]
        self.fake.token("v2", SECOND_EXPIRY)
        self.assertIn("identity or group changed", self.sync(expected=1))
        self.assertEqual(len(self.fake.writes), 1)

    @unittest.skipUnless(hasattr(socket, "AF_UNIX") and os.name != "nt", "Unix socket test")
    def test_myapi_export_over_unix_socket(self):
        path = self.config.with_name("export.socket")
        source = self.enterContext(serve(self.fake, source=True, socket_path=path))
        config = json.loads(self.config.read_text(encoding="utf-8"))
        del config["source_url"]
        config["source_socket"] = source
        self.config.write_text(json.dumps(config), encoding="utf-8")

        self.assertIn("created", self.sync())
        self.fake.token("v2", SECOND_EXPIRY)
        self.assertIn("updated", self.sync())
        self.assertEqual(self.fake.rows[501]["credentials"]["access_token"], "fake-access-v2")

    @unittest.skipUnless(hasattr(socket, "AF_UNIX") and os.name != "nt", "Unix socket test")
    def test_export_pairing_probe_drives_all_three_stages(self):
        path = self.config.with_name("pairing.socket")
        source = self.enterContext(serve(self.fake, source=True, socket_path=path))
        driver = SCRIPT.with_name("probe_codex_sync_export.py")
        command = [
            sys.executable, "-B", str(driver),
            "--source-socket", source, "--channel-id", str(CHANNEL),
        ]
        with subprocess.Popen(
            command, env=self.env, text=True, stdin=subprocess.PIPE,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        ) as process:
            try:
                self.assertEqual(process.stdout.readline(), "created\n")
                self.fake.token("v2", SECOND_EXPIRY)
                process.stdin.write("rotate\n")
                process.stdin.flush()
                self.assertEqual(process.stdout.readline(), "rotated\n")
                self.fake.export = {"channel_id": CHANNEL, "enabled": False}
                stdout, stderr = process.communicate("disable\n", timeout=30)
                self.assertEqual(process.returncode, 0, stderr)
                self.assertEqual(stdout, "disabled\n")
            finally:
                if process.poll() is None:
                    process.kill()

    def test_refuses_redirect_and_global_admin_key(self):
        self.fake.redirect_export = self.target
        self.assertIn("HTTP 302", self.sync(expected=1))
        self.assertEqual(self.fake.writes, [])
        self.env["SUB2API_CODEX_SYNC_ADMIN_KEY"] = "global-admin"
        self.assertIn("scoped sub2api admin Key", self.sync(expected=1))


if __name__ == "__main__":
    unittest.main()
