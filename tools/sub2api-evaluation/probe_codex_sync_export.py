#!/usr/bin/env python3
"""Drive the synchronization script against a synthetic MyAPI Unix listener."""

import argparse
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

from sync_codex_channels import API, source_snapshot
from test_sync_codex_channels import ADMIN_KEY, GROUP, SCRIPT, FakeGateways, serve


def require(condition, description):
    if not condition:
        raise RuntimeError(description)


def synchronize(config, state, source_key, expected_status, expected_code=0, target_key=ADMIN_KEY):
    result = subprocess.run(
        [sys.executable, str(SCRIPT), "--config", str(config), "--state", str(state)],
        env={
            **os.environ,
            "MYAPI_CODEX_SYNC_TOKEN": source_key,
            "SUB2API_CODEX_SYNC_ADMIN_KEY": target_key,
        },
        text=True, capture_output=True, check=False, timeout=25,
    )
    output = result.stdout + result.stderr
    require(result.returncode == expected_code, "unexpected synchronization exit code")
    if expected_status is not None:
        require(expected_status in output, "missing expected synchronization status")
    return output


def next_stage(stage):
    require(sys.stdin.readline().strip() == stage, f"expected {stage} fixture stage")


def probe(socket_path, channel_id, source_key):
    fake = FakeGateways()
    source = API(None, {"Authorization": f"Bearer {source_key}"}, source=True, socket_path=socket_path)
    export_path = f"/api/internal/codex-sync/channels/{channel_id}"
    output = []
    with serve(fake, source=False) as target, tempfile.TemporaryDirectory() as work:
        config = Path(work) / "config.json"
        state = Path(work) / "state.json"
        config.write_text(json.dumps({
            "source_socket": socket_path, "source_name": "myapi-integration",
            "target_url": target, "target_group_id": GROUP, "channel_ids": [channel_id],
        }), encoding="utf-8")

        denied = synchronize(
            config, state, "synthetic-invalid-management-key", None, expected_code=1,
        )
        require(any(f"MyAPI export returned HTTP {status}" in denied for status in (401, 403)),
                "actual MyAPI listener did not deny the invalid credential")
        require(not fake.writes and not state.exists(), "denied export caused a destination write")
        output.append(denied)

        first = source_snapshot(source.request("GET", export_path), channel_id)
        require(first is not None, "initial channel was disabled")
        first_credentials, first_version, first_expiry = first
        output.append(synchronize(config, state, source_key, "created"))
        require(len(fake.rows) == 1 and len(fake.writes) == 1, "initial sync did not create exactly one account")
        account_id = next(iter(fake.rows))
        account = fake.rows[account_id]
        require(account["credentials"] == first_credentials
                and account["expires_at"] == first_expiry
                and account["group_ids"] == [GROUP], "initial exported credentials did not reach the destination")
        print("created", flush=True)

        next_stage("rotate")
        second = source_snapshot(source.request("GET", export_path), channel_id)
        require(second is not None, "rotated channel was disabled")
        second_credentials, second_version, second_expiry = second
        require(
            second_version != first_version and second_expiry > first_expiry
            and second_credentials["access_token"] != first_credentials["access_token"]
            and second_credentials["chatgpt_account_id"] == first_credentials["chatgpt_account_id"],
            "fixture did not rotate the access token and preserve the account identity",
        )
        output.append(synchronize(config, state, source_key, "updated"))
        require(list(fake.rows) == [account_id] and len(fake.writes) == 2
                and fake.writes[-1][:2] == ("PUT", f"/api/v1/admin/accounts/{account_id}")
                and account["credentials"] == second_credentials and account["expires_at"] == second_expiry,
                "rotation did not update the same account ID")
        print("rotated", flush=True)

        next_stage("disable")
        require(source_snapshot(source.request("GET", export_path), channel_id) is None,
                "disabled export included a token or stayed enabled")
        output.append(synchronize(config, state, source_key, "disabled at source"))
        require(
            list(fake.rows) == [account_id] and len(fake.writes) == 3
            and fake.writes[-1][:2] == ("POST", f"/api/v1/admin/accounts/{account_id}/schedulable")
            and account["schedulable"] is False,
            "source disable did not stop scheduling on the same target account",
        )

        logs_and_state = "".join(output) + state.read_text(encoding="utf-8")
        for secret in (source_key, ADMIN_KEY, first_credentials["access_token"], second_credentials["access_token"]):
            require(secret not in logs_and_state, "a credential appeared in the script's logs or state")
        require("refresh_token" not in json.dumps(fake.writes), "refresh token field reached the destination")
        print("disabled", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-socket", required=True)
    parser.add_argument("--channel-id", type=int, required=True)
    args = parser.parse_args()
    source_key = os.environ.get("MYAPI_CODEX_SYNC_TOKEN", "")
    require(bool(source_key), "fixture must supply a synthetic export key")
    probe(args.source_socket, args.channel_id, source_key)


if __name__ == "__main__":
    main()
