#!/usr/bin/env python3
"""Pair MyAPI's synthetic export with the original sub2api Redis fixture."""

import argparse
import json
import os
import tempfile
from pathlib import Path

from probe_codex_sync_export import next_stage, require, synchronize
from sync_codex_channels import API, SyncError, source_snapshot


ACCOUNTS = "/api/v1/admin/accounts"
CONTROL = "/__fixture/codex-sync"


def probe(socket_path, channel_id, source_key):
    ready = Path(__file__).with_name("redis-sync-target.ci.json")
    target_config = json.loads(ready.read_text(encoding="utf-8"))
    target_url = target_config["url"]
    require(target_url.startswith("http://127.0.0.1:"), "target fixture must be on loopback")
    admin_key = target_config["admin_key"]
    group_id = target_config["group_id"]
    readonly = API(target_url, {"x-api-key": target_config["readonly_key"]})
    control = API(target_url, {"X-Sync-Probe": target_config["probe_key"]})
    source = API(None, {"Authorization": f"Bearer {source_key}"}, source=True, socket_path=socket_path)
    export_path = f"/api/internal/codex-sync/channels/{channel_id}"

    with tempfile.TemporaryDirectory() as work:
        config = Path(work) / "config.json"
        state = Path(work) / "state.json"
        config.write_text(json.dumps({
            "source_socket": socket_path, "source_name": "myapi-integration",
            "target_url": target_url, "target_group_id": group_id, "channel_ids": [channel_id],
        }), encoding="utf-8")

        denied = synchronize(config, state, "invalid-synthetic-source-key", None, expected_code=1, target_key=admin_key)
        require(any(f"MyAPI export returned HTTP {status}" in denied for status in (401, 403)),
                "invalid source principal was not rejected")
        require(not state.exists(), "source rejection unexpectedly wrote consumer state")

        initial = source_snapshot(source.request("GET", export_path), channel_id)
        require(initial is not None, "synthetic source did not start enabled")
        first, first_version, first_expiry = initial
        try:
            readonly.request("POST", ACCOUNTS, {
                "name": "synthetic-denied-account", "platform": "openai", "type": "oauth",
                "group_ids": [group_id], "credentials": first,
                "expires_at": first_expiry, "auto_pause_on_expired": True,
            })
        except SyncError as err:
            require(str(err) == "sub2api admin returned HTTP 403",
                    "original sub2api did not deny the read-only principal")
        else:
            raise RuntimeError("read-only principal wrote an account")
        control.request("POST", CONTROL, {"stage": "empty"})

        output = [denied, synchronize(config, state, source_key, "created", target_key=admin_key)]
        created = control.request("POST", CONTROL, {"stage": "created", "access_token": first["access_token"]})
        account_id = created["account_id"]
        require(account_id > 0, "target fixture did not confirm the account")
        print("created", flush=True)

        next_stage("rotate")
        rotated = source_snapshot(source.request("GET", export_path), channel_id)
        require(rotated is not None, "rotated source did not stay enabled")
        second, second_version, second_expiry = rotated
        require(
            first_version != second_version and second_expiry > first_expiry
            and first["chatgpt_account_id"] == second["chatgpt_account_id"]
            and first["access_token"] != second["access_token"],
            "source fixture did not rotate the same account",
        )
        output.append(synchronize(config, state, source_key, "updated", target_key=admin_key))
        result = control.request("POST", CONTROL, {"stage": "rotated", "access_token": second["access_token"]})
        require(result["account_id"] == account_id, "rotation changed destination account ID")
        print("rotated", flush=True)

        next_stage("disable")
        require(source_snapshot(source.request("GET", export_path), channel_id) is None,
                "disabled source remained enabled or exported its token")
        output.append(synchronize(config, state, source_key, "disabled at source", target_key=admin_key))
        result = control.request("POST", CONTROL, {"stage": "disabled"})
        require(result["account_id"] == account_id, "disable changed destination account ID")

        state_and_logs = "".join(output) + state.read_text(encoding="utf-8")
        for secret in (source_key, admin_key, first["access_token"], second["access_token"]):
            require(secret not in state_and_logs, "secret reached consumer output or local state")
        control.request("POST", CONTROL, {"stage": "done"})
        print("disabled", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-socket", required=True)
    parser.add_argument("--channel-id", type=int, required=True)
    args = parser.parse_args()
    source_key = os.environ.get("MYAPI_CODEX_SYNC_TOKEN", "")
    require(bool(source_key), "a synthetic export key is required")
    probe(args.source_socket, args.channel_id, source_key)


if __name__ == "__main__":
    main()
