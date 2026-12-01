"""Rehearse beta.70 using the original Full images on an isolated Actions runner."""

import contextlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import sys
import time

from rehearse_beta69_sqlite_cutover import (
    Bundle, OPTIONS, check_database,
    check_runtime_options, check_wal_backup, create_container, cutover,
    verify_image,
)

def require_unused_database(path):
    paths = [path, *(sidecar for suffix in ("-wal", "-shm")
                     if (sidecar := path.with_name(path.name + suffix)).exists())]
    check = subprocess.run(
        ["sudo", "-n", "fuser", *map(str, paths)],
        capture_output=True, text=True, timeout=10, check=False,
    )
    if check.returncode == 0:
        raise cutover.GateFailure("database_in_use")
    assert check.returncode == 1 and not check.stderr.strip(), "Cannot verify SQLite file use"

@contextlib.contextmanager
def readonly_connection_after_transaction(path):
    uri = path.as_uri() + "?mode=ro"
    with contextlib.closing(sqlite3.connect(uri, uri=True)) as reader:
        with reader:
            reader.execute("PRAGMA query_only=ON")
            reader.execute("BEGIN")
            assert reader.execute("SELECT COUNT(*) FROM logs").fetchone()[0] > 0
        assert not reader.in_transaction
        yield

def monitor_check(instance, mode, credentials):
    harness = Path(__file__).with_name("rehearse_live_monitor.mjs").resolve()
    tag = "myapi-smoke-fixture:bun-full-46644419207-1"
    result = subprocess.run(
        ["docker", "run", "--rm", "-i", "--pull", "never", "--network", f"container:{instance}",
         "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
         "--mount", f"type=bind,src={harness},dst=/rehearse.mjs,readonly",
         "--entrypoint", "bun", tag, "/rehearse.mjs", mode],
        input=json.dumps(credentials), capture_output=True, text=True, timeout=45,
    )
    if result.returncode != 0:
        print(result.stderr, file=sys.stderr)
        raise AssertionError(f"Monitoring fixture {mode} failed")
    return json.loads(result.stdout)


root = Path(os.environ["RUNNER_TEMP"]).resolve() / "live-monitor-cutover"
previous_bundle = Bundle(
    "quota-window", 15356856955, 15355964406, "46376223400",
    "8128753419e9d482c8bfd17a77b52755b57ef26c", "5fc822b0cc122f1aac052b34212391cd51c2b67b",
    "a8f14eaed49bf42d27a5463ae0d9e610827d62b19f3eace2cd9697642ec69a41", "076cacbee84b678fc537e68b6825e923c92d42d3d05f2a4f0566cd53e0dcbea7", "40f2d0cb62fc8639205de23120395f6d8cc85617ad533f95d65ee2bc3c0dd7f2",
    "sha256:b0d57c47fc99d673608df51b7a6cdf4930d8ffc688f8dd897a0b0b5d9864f9a7", "sha256:619b7a141eeeb8685b6ab353ac2e0256a86c88cb0e4d0664d7108baad905abe7",
)
candidate_bundle = Bundle(
    "beta70", int(os.environ["CANDIDATE_ARTIFACT"]), int(os.environ["CANDIDATE_RECORD"]),
    "46644419207", "747fe1f2c00e320705cea1e09b9238db5ea27622", "f6e442977e175b113b5f3e06f3f3c5f46f310f7f",
    os.environ["CANDIDATE_ZIP_SHA256"], os.environ["CANDIDATE_RECORD_SHA256"],
    os.environ["CANDIDATE_BUNDLE_MANIFEST"], os.environ["CANDIDATE_BUILDX_MANIFEST"],
    os.environ["CANDIDATE_CONFIG"],
)
info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
engine = {
    "version": info["ServerVersion"], "storage_driver": info["Driver"],
    "storage_type": dict(info["DriverStatus"]).get("driver-type"),
    "cgroup_version": info["CgroupVersion"],
}
assert (info["OSType"], info["Architecture"], engine["cgroup_version"]) == ("linux", "x86_64", "2")
assert (engine["storage_driver"], engine["storage_type"]) == ("overlayfs", "io.containerd.snapshotter.v1")
assert info["OomKillDisable"] is False
previous = verify_image(root, previous_bundle)
candidate = verify_image(root, candidate_bundle)
old_id = previous["archive_oci_manifest_and_loaded_image_id"]
new_id = candidate["archive_oci_manifest_and_loaded_image_id"]
assert old_id == "sha256:f2b642f378edaaf917343ee4718b2ae466e5412c6aa4f6f131887e7443e9bf3f"
assert new_id == "sha256:e589bb83feb9bb12c1edb94b71d5db3b88f24a99de768b3dbb798d2444e8e8f2"
assert old_id != new_id, "The images must be distinguished by their OCI identity"

live = root / "live"
live.mkdir()
db = live / "my-api.db"
backup = root / "precutover.db"
secret = secrets.token_hex(32)
previous_version = "0.2.0-beta.69"
candidate_version = "0.2.0-beta.70"
# Administrative user creation accepts passwords of at most 20 characters.
credentials = {"root": secrets.token_hex(24), "admin": secrets.token_hex(9), "member": secrets.token_hex(9)}
expected = cutover.expected_accounting(True)

with create_container(old_id, live, secret) as seed:
    cutover.start_and_read_status(seed, previous_version)
    monitor_check(seed, "setup", credentials)
    ids = cutover.seed_account(db)
    with contextlib.closing(sqlite3.connect(db)) as connection, connection:
        assert connection.execute("PRAGMA journal_mode").fetchone() == ("wal",)
        connection.executemany("INSERT INTO options(key, value) VALUES (?, ?)", OPTIONS.items())
    cutover.record_charge(db, ids, cutover.OLD_CHARGE, 17)
    cutover.docker("stop", "--time", "30", seed)
    assert cutover.docker_state(seed)["ExitCode"] == 0

with create_container(old_id, live, secret) as old, create_container(new_id, live, secret) as new:
    cutover.start_and_read_status(old, previous_version)
    check_runtime_options(old, old_id)
    cutover.assert_unstarted(new)
    expected_options = check_database(db, cutover.expected_accounting(False))
    cutover.record_charge(db, ids, cutover.LATE_CHARGE, 29)
    stop_started = time.monotonic()
    cutover.docker("stop", "--time", "30", old)
    old_state = cutover.docker_state(old)
    assert old_state["Status"] == "exited" and old_state["ExitCode"] == 0
    cutover.assert_unstarted(new)
    require_unused_database(db)
    cutover.pass_cutover_gate(db, backup, expected)
    check_database(db, expected, expected_options)
    check_database(backup, expected, expected_options)
    require_unused_database(db)
    require_unused_database(backup)
    cutover.start_and_read_status(new, candidate_version)
    stop_to_healthy = round(time.monotonic() - stop_started, 3)
    check_runtime_options(new, new_id)
    monitor = monitor_check(new, "verify", credentials)
    assert not cutover.docker_state(old)["Running"]
    check_database(db, expected, expected_options)
    check_wal_backup(db, root / "wal-backup.db", expected, expected_options)

rejected = []
for reason in ("database_in_use", "unclosed_readonly_connection", "integrity", "foreign_keys", "accounting"):
    fixture = root / reason
    fixture.mkdir()
    rejected_db = fixture / db.name
    rejected_backup = root / f"{reason}-backup.db"
    cutover.create_backup(backup, rejected_db)
    with create_container(new_id, fixture, secret) as new:
        if reason == "integrity":
            cutover.damage_btree(rejected_db)
        elif reason == "foreign_keys":
            cutover.violate_foreign_key(rejected_db)
        scope = contextlib.nullcontext()
        expected_failure = reason
        if reason == "database_in_use":
            scope = cutover.exclusive_writer(rejected_db)
        elif reason == "unclosed_readonly_connection":
            with contextlib.closing(sqlite3.connect(rejected_db)) as setup:
                assert setup.execute("PRAGMA journal_mode=WAL").fetchone() == ("wal",)
            scope = readonly_connection_after_transaction(rejected_db)
            expected_failure = "database_in_use"
        with scope:
            try:
                require_unused_database(rejected_db)
                cutover.pass_cutover_gate(
                    rejected_db, rejected_backup,
                    cutover.expected_accounting(reason != "accounting"), timeout=1,
                )
            except cutover.GateFailure as error:
                assert str(error) == expected_failure, (reason, str(error))
            else:
                raise AssertionError(f"{reason} did not block the cutover")
        cutover.assert_unstarted(new)
        assert not rejected_backup.exists()
        if reason == "unclosed_readonly_connection":
            require_unused_database(rejected_db)
            cutover.pass_cutover_gate(rejected_db, rejected_backup, expected)
            check_database(rejected_db, expected, expected_options)
            check_database(rejected_backup, expected, expected_options)
            require_unused_database(rejected_db)
            require_unused_database(rejected_backup)
            cutover.assert_unstarted(new)
    rejected.append(reason)

report = {
    "docker_engine": engine, "previous": previous, "candidate": candidate,
    "version": candidate_version, "previous_version": previous_version, "edition": "full", "network": "none", "sqlite_journal_mode": "wal",
    "old_service_exited_before_backup": True, "sqlite_files_unused_at_cutover": True,
    "unclosed_readonly_connection_blocked_after_transaction": True,
    "sqlite_files_unused_after_backup_and_verification": True,
    "configuration_and_switches_preserved": len(expected_options),
    "integrity_and_foreign_keys_checked": ["original", "offline backup", "upgraded", "WAL backup"],
    "backup_includes_uncheckpointed_wal_write": True,
    "live_monitor": monitor,
    "late_charge_occurrences_per_database": 1, "final_accounting": expected["totals"],
    "stop_to_healthy_seconds": stop_to_healthy, "rejected_cutover_gates": rejected,
}
rendered = json.dumps(report, indent=2) + "\n"
print(rendered)
(root / "report.json").write_text(rendered, encoding="utf-8")
with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a", encoding="utf-8") as output:
    output.write("## Full containerd cutover rehearsal\n\n```json\n" + rendered + "```\n")
