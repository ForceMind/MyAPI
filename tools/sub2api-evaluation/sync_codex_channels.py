#!/usr/bin/env python3
"""Copy selected MyAPI Codex access tokens into a private sub2api group."""

import argparse
import hashlib
import http.client
import json
import os
import re
import socket
import sys
import tempfile
import time
from datetime import datetime
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener


ACCOUNTS = "/api/v1/admin/accounts"
SOURCE_FIELDS = {
    "channel_id", "enabled", "account_id", "access_token", "expires_at",
    "version", "model_mapping",
}


class SyncError(Exception):
    pass


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def valid_id(value):
    return type(value) is int and value > 0


def base_url(value):
    if not isinstance(value, str):
        raise SyncError("invalid server URL")
    url = urlsplit(value)
    loopback = url.hostname in ("localhost", "127.0.0.1", "::1")
    if (
        not url.hostname or url.username is not None or url.password is not None
        or url.path not in ("", "/") or url.query or url.fragment
        or not (url.scheme == "https" or (url.scheme == "http" and loopback))
    ):
        raise SyncError("server URL must be an HTTPS origin or a loopback HTTP origin")
    return value.rstrip("/")


class UnixHTTPConnection(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__("localhost", timeout=15)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self.path)


class API:
    def __init__(self, origin, headers, source=False, socket_path=None):
        if socket_path is not None and (
            not isinstance(socket_path, str) or not Path(socket_path).is_absolute()
            or "\0" in socket_path or not hasattr(socket, "AF_UNIX")
        ):
            raise SyncError("source_socket must be an absolute Unix socket path")
        self.socket_path = socket_path
        self.origin = f"unix:{socket_path}" if socket_path is not None else base_url(origin)
        self.headers = {"Accept": "application/json", **headers}
        self.source = source
        self.opener = build_opener(ProxyHandler({}), NoRedirect())

    def request(self, method, path, payload=None):
        headers = dict(self.headers)
        body = None
        if payload is not None:
            headers["Content-Type"] = "application/json"
            body = json.dumps(payload).encode()
        service = "MyAPI export" if self.source else "sub2api admin"
        try:
            if self.socket_path is not None:
                connection = UnixHTTPConnection(self.socket_path)
                try:
                    connection.request(method, path, body=body, headers=headers)
                    with connection.getresponse() as reply:
                        if not 200 <= reply.status < 300:
                            raise SyncError(f"{service} returned HTTP {reply.status}")
                        raw = reply.read(1024 * 1024 + 1)
                finally:
                    connection.close()
            else:
                req = Request(self.origin + path, data=body, headers=headers, method=method)
                with self.opener.open(req, timeout=15) as reply:
                    raw = reply.read(1024 * 1024 + 1)
            if len(raw) > 1024 * 1024:
                raise SyncError(f"{service} response too large")
            result = json.loads(raw)
        except HTTPError as err:
            err.close()
            raise SyncError(f"{service} returned HTTP {err.code}") from None
        except (URLError, OSError, ValueError, http.client.HTTPException):
            raise SyncError(f"{service} request failed or returned invalid JSON") from None
        success = isinstance(result, dict) and (
            result.get("success") is True if self.source
            else type(result.get("code")) is int and result["code"] == 0
        )
        if not success or not isinstance(result.get("data"), dict):
            raise SyncError(f"{service} response did not confirm success")
        return result["data"]


def read_json(path):
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError):
        raise SyncError("could not read a configuration or state file") from None


def save_state(path, state):
    try:
        with tempfile.NamedTemporaryFile(
            mode="w", dir=path.parent, encoding="utf-8", delete=False,
        ) as output:
            temporary = Path(output.name)
            json.dump(state, output, indent=2, sort_keys=True)
            output.write("\n")
            output.flush()
            os.fsync(output.fileno())
        os.replace(temporary, path)
    except OSError:
        raise SyncError("could not save sync state") from None
    finally:
        if "temporary" in locals():
            temporary.unlink(missing_ok=True)


def source_snapshot(data, channel_id):
    if set(data) - SOURCE_FIELDS or not valid_id(data.get("channel_id")) or data["channel_id"] != channel_id:
        raise SyncError("unexpected fields or channel ID in export")
    if type(data.get("enabled")) is not bool:
        raise SyncError("export omitted the channel enabled flag")
    if not data["enabled"]:
        if "access_token" in data:
            raise SyncError("disabled channel export contained a token")
        return None
    for key in ("account_id", "access_token", "expires_at", "version"):
        if not isinstance(data.get(key), str) or not data[key].strip():
            raise SyncError(f"export omitted {key}")
    if data["version"] == data["access_token"] or not re.fullmatch(r"[A-Za-z0-9_.:-]{1,128}", data["version"]):
        raise SyncError("invalid export version")
    mapping = data.get("model_mapping")
    if not isinstance(mapping, dict) or not mapping or not all(
        model.strip() and isinstance(target, str) and target.strip()
        for model, target in mapping.items()
    ):
        raise SyncError("export must contain a nonempty model mapping")
    try:
        expires = datetime.fromisoformat(data["expires_at"].replace("Z", "+00:00"))
        if expires.tzinfo is None:
            raise ValueError
        expiry = int(expires.timestamp())
    except (ValueError, OverflowError, OSError):
        raise SyncError("export expiry must be an RFC3339 timestamp") from None
    if expiry <= time.time():
        raise SyncError("exported access token has expired")
    credentials = {
        "access_token": data["access_token"],
        "chatgpt_account_id": data["account_id"],
        "expires_at": expiry,
        "model_mapping": mapping,
    }
    return credentials, data["version"], expiry


def verified_target(data, name, group_id):
    if (
        not isinstance(data, dict) or not valid_id(data.get("id"))
        or data.get("name") != name or data.get("platform") != "openai"
        or data.get("type") != "oauth" or data.get("group_ids") != [group_id]
    ):
        raise SyncError("destination account identity or group changed")
    return data


def find_target(target, name, group_id):
    filters = urlencode({
        "search": name, "group": group_id, "platform": "openai",
        "type": "oauth", "page_size": 100,
    })
    data = target.request("GET", f"{ACCOUNTS}?{filters}")
    items = data.get("items")
    if not isinstance(items, list) or data.get("pages", 0) not in (0, 1):
        raise SyncError("could not determine whether the account name is unique")
    if not all(isinstance(item, dict) for item in items):
        raise SyncError("invalid destination account list")
    matches = [item for item in items if item.get("name") == name]
    if len(matches) > 1:
        raise SyncError("multiple destination accounts match the source")
    return verified_target(matches[0], name, group_id) if matches else None


def sync_channel(source, target, state, state_path, channel_id):
    name = f"myapi-{state['source_name']}-{channel_id}"
    group_id = state["target_group_id"]
    entries = state["channels"]
    key = str(channel_id)
    entry = entries.get(key)
    snapshot = source_snapshot(
        source.request("GET", f"/api/internal/codex-sync/channels/{channel_id}"),
        channel_id,
    )
    account = None
    if entry is not None:
        account_id = entry.get("id")
        if account_id is None:
            account = find_target(target, name, group_id)
            if account is None:
                raise SyncError("previous create is unconfirmed; no second account was created")
            entry["id"] = account["id"]
            save_state(state_path, state)
        else:
            account = verified_target(
                target.request("GET", f"{ACCOUNTS}/{account_id}"), name, group_id,
            )
            if account["id"] != account_id:
                raise SyncError("destination returned an unexpected account ID")

    if snapshot is None:
        if account is not None and account.get("schedulable") is True:
            result = target.request(
                "POST", f"{ACCOUNTS}/{account['id']}/schedulable", {"schedulable": False},
            )
            if result.get("id") != account["id"]:
                raise SyncError("destination did not confirm the pause")
        return "disabled at source"

    credentials, version, expiry = snapshot
    account_id = credentials["chatgpt_account_id"]
    if entry is not None and entry["upstream_account_id"] != account_id:
        raise SyncError("source channel changed its Codex account identity")
    fingerprint = hashlib.sha256(credentials["access_token"].encode()).hexdigest()
    if entry is not None and entry.get("version") == version:
        if entry["expiry"] != expiry or entry["fingerprint"] != fingerprint:
            raise SyncError("same version contains different credentials")
        return "already synchronized"
    if entry is not None and (
        expiry < entry.get("expiry", 0)
        or (expiry == entry.get("expiry") and fingerprint != entry.get("fingerprint"))
    ):
        raise SyncError("export would roll back the credential expiry or changed the token without extending it")

    update = {"credentials": credentials, "expires_at": expiry, "auto_pause_on_expired": True}
    if account is None:
        if find_target(target, name, group_id) is not None:
            raise SyncError("destination account already exists without local ownership state")
        entry = {"upstream_account_id": account_id}
        entries[key] = entry
        save_state(state_path, state)
        result = target.request("POST", ACCOUNTS, {
            **update, "name": name, "platform": "openai", "type": "oauth",
            "group_ids": [group_id],
        })
        if not valid_id(result.get("id")):
            raise SyncError("destination did not confirm the new account ID")
        entry["id"] = result["id"]
        action = "created"
    else:
        result = target.request("PUT", f"{ACCOUNTS}/{account['id']}", update)
        if result.get("id") != account["id"]:
            raise SyncError("destination did not confirm the updated account ID")
        action = "updated"
    entry.update(version=version, expiry=expiry, fingerprint=fingerprint)
    save_state(state_path, state)
    if account is not None and (account.get("status") != "active" or account.get("schedulable") is False):
        return f"{action}; existing scheduling status preserved"
    return action


def run(config_path, state_path, interval):
    config = read_json(config_path)
    if not isinstance(config, dict):
        raise SyncError("configuration must be an object")
    name = config.get("source_name")
    group_id = config.get("target_group_id")
    ids = config.get("channel_ids")
    if not isinstance(name, str) or not re.fullmatch(r"[a-z0-9-]{1,32}", name):
        raise SyncError("source_name must be a stable lowercase identifier")
    if not valid_id(group_id) or not isinstance(ids, list) or not ids or not all(map(valid_id, ids)) or len(set(ids)) != len(ids):
        raise SyncError("set a target group ID and unique source channel IDs")
    source_token = os.environ.get("MYAPI_CODEX_SYNC_TOKEN", "")
    target_token = os.environ.get("SUB2API_CODEX_SYNC_ADMIN_KEY", "")
    if not source_token or not target_token.startswith("adm_sc_"):
        raise SyncError("set the MyAPI export token and a scoped sub2api admin Key")
    if ("source_url" in config) == ("source_socket" in config):
        raise SyncError("set either source_socket or source_url")
    source = API(
        config.get("source_url"), {"Authorization": f"Bearer {source_token}"},
        source=True, socket_path=config.get("source_socket"),
    )
    target = API(config.get("target_url"), {"x-api-key": target_token})
    identity = {
        "source_name": name, "source_url": source.origin, "target_url": target.origin,
        "target_group_id": group_id,
    }
    lock = state_path.with_name(state_path.name + ".lock")
    try:
        handle = os.open(lock, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except OSError:
        raise SyncError("could not acquire the state lock; check for another sync process") from None
    try:
        os.close(handle)
        state = read_json(state_path) if state_path.exists() else {**identity, "channels": {}}
        if (
            not isinstance(state, dict) or not isinstance(state.get("channels"), dict)
            or any(state.get(key) != value for key, value in identity.items())
        ):
            raise SyncError("state belongs to a different source or target")
        while True:
            failures = 0
            for channel_id in ids:
                try:
                    action = sync_channel(source, target, state, state_path, channel_id)
                    print(f"channel {channel_id}: {action}", flush=True)
                except SyncError as err:
                    print(f"channel {channel_id}: {err}", file=sys.stderr, flush=True)
                    failures += 1
            if not interval:
                return int(failures != 0)
            time.sleep(interval)
    finally:
        lock.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", type=Path, required=True)
    parser.add_argument("--state", type=Path, required=True)
    parser.add_argument("--interval", type=int, default=0, help="poll seconds; omit to run once")
    args = parser.parse_args()
    if args.interval < 0:
        parser.error("--interval must be nonnegative")
    try:
        return run(args.config, args.state, args.interval)
    except SyncError as err:
        print(err, file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        return 130


if __name__ == "__main__":
    sys.exit(main())
