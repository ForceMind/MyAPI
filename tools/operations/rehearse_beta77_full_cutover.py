"""Rehearse beta.72 to beta.77 using the original Full images on an isolated Actions runner."""

import contextlib
import json
import os
from pathlib import Path
import re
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
    tag = "myapi-smoke-fixture:bun-full-47035748789-1"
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


root = Path(os.environ["RUNNER_TEMP"]).resolve() / "beta77-full-cutover"
previous_bundle = Bundle(
    "beta72", 15685643184, 15685713092, "47035748789",
    "a856f3c186e90890f2d153aa5a7baf374c1393c8", "2ed1d1d9dc70b3a78a54645d1311df0c6236ceec",
    "19cb8c830b7c6221c908bec21c8aaffa4d70dc50c8547d1845d508f80745c9d3", "1b71314c75e4afc9e89b282f439af80a7602f864f9da9c7b14e9a819f6587e4a", "0268fc73b46cf25904636f6eca4b4c8d6ed1797d2a8c7c9246e4559ba50d1323",
    "sha256:453c44ad601be2f007ec9c5bc7afb0ef422244c555e5be7e74c9200b92fc5a5e", "sha256:53e55951f0ec875d04b47df66f095894da0285ae0d197952f970ddcc67d16cd5",
)

def require_digest(name, prefix=""):
    value = os.environ[name]
    assert re.fullmatch(prefix + r"[0-9a-f]{64}", value), name
    return value


assert os.environ["GITHUB_RUN_ATTEMPT"] == "1", "Use one exact producer attempt"
candidate_bundle = Bundle(
    "beta77", int(os.environ["CANDIDATE_ARTIFACT"]), int(os.environ["CANDIDATE_RECORD"]),
    os.environ["GITHUB_RUN_ID"],
    "68923daa30d256152ce67d38c98fa6fd6f5a0d68", "3dabaa331c57d070f02fed08ab01e7e77e104aa8",
    require_digest("CANDIDATE_ZIP"), require_digest("CANDIDATE_RECORD_ZIP"),
    require_digest("CANDIDATE_BUNDLE_MANIFEST"), require_digest("CANDIDATE_BUILDX", "sha256:"),
    require_digest("CANDIDATE_CONFIG", "sha256:"),
)
assert candidate_bundle.artifact != candidate_bundle.build_record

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
assert old_id == "sha256:6d3ba7516579cbc1b51a316366a7dcf949f8281c657d5eef16244643ee7aa3a4"
assert old_id != new_id, "The images must be distinguished by their OCI identity"

live = root / "live"
live.mkdir()
db = live / "my-api.db"
backup = root / "precutover.db"
secret = secrets.token_hex(32)
previous_version = "0.2.0-beta.72"
candidate_version = "0.2.0-beta.77"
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
    "workflow_sha": os.environ["GITHUB_SHA"], "producer_attempt": os.environ["GITHUB_RUN_ATTEMPT"],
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
