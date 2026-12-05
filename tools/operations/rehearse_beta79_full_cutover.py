"""Rehearse beta.78 to beta.79 with the two original Full bundles in Actions."""

import contextlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import time

from rehearse_beta69_sqlite_cutover import (
    Bundle,
    OPTIONS,
    check_database,
    check_runtime_options,
    check_wal_backup,
    create_container,
    cutover,
    file_hash,
    verify_image,
)


ACTIONS_API = "repos/ForceMind/MyAPI/actions"
PREVIOUS = Bundle(
    version="beta78",
    artifact=15815840612,
    build_record=15816260465,
    run="47280412401",
    source="a7691b76fe9cb9fc3baaf66cd5b81dc69a479b86",
    tree="bbde877bd58afb50eb628e382acd2748a0c82e41",
    zip_hash="9b92e8979e2e2618f459839a1d41000418163ea49a366f41fc53d67953c9e4ac",
    record_hash="17a4c1a49cf40839cc03b9e271bd78f767a308e235396f9b8aa8cab7340a892d",
    bundle_manifest_hash="1585640a5520abad965e235ae62062a1bf006cd443f99e62ed366a1392584bc9",
    buildx_manifest="sha256:a31466d4627950461ec27baebf208c300ef205b9e7883be125162b6d22fd6479",
    config="sha256:87493c3a370ee5be3d8d2439be8bd3eca22162b2591c83fb49332b0f699770da",
)
CANDIDATE = Bundle(
    version="beta79",
    artifact=15933650652,
    build_record=15933046959,
    run="47520812102",
    source="5b0b9e34b7b1ae728bce96d37661e6743e075693",
    tree="6d212de75f68cc44a24f572b9ca737f0da072bc8",
    zip_hash="ba7f4247dea40ee79b02d0e8525b3bbc52e140eafcf8b23db8770d883cd639f3",
    record_hash="a936cea4d16d41b398b0b814fa479c9e8929be660d0adba80304a3d1cdaa025e",
    bundle_manifest_hash="f9fd37e73af15f361bea7251a987694e040488b123097c8d65999dbf8a97c7df",
    buildx_manifest="sha256:1804a864751f946abcfcaf3682f039946a3c05c6d9d0442e751ea8aea7e8a482",
    config="sha256:725e7129840c3e0b1da576fb8cf3c58943b03b04c5174ef99a37147dd4753911",
)
PREVIOUS_OCI = "sha256:434fa4555dbd6303b8c4e77680c8056d3b36642bd8f4e1c29c875f922128aff9"


def github_metadata(endpoint):
    return json.loads(subprocess.check_output(
        ["gh", "api", f"{ACTIONS_API}/{endpoint}"], text=True, timeout=30,
    ))


def download_bundle(root, bundle, producer_sha, workflow, event):
    run = github_metadata(f"runs/{bundle.run}")
    assert (
        run["id"], run["head_sha"], run["head_branch"], run["run_attempt"],
        run["status"], run["conclusion"], run["path"], run["event"],
    ) == (int(bundle.run), producer_sha, "dev", 1, "completed", "success", workflow, event), "Unexpected producer run"

    for artifact_id, digest, suffix in (
        (bundle.artifact, bundle.zip_hash, "zip"),
        (bundle.build_record, bundle.record_hash, "dockerbuild"),
    ):
        metadata = github_metadata(f"artifacts/{artifact_id}")
        assert metadata["id"] == artifact_id and metadata["workflow_run"]["id"] == int(bundle.run)
        assert metadata["expired"] is False and metadata["digest"] == f"sha256:{digest}"
        destination = root / f"{bundle.version}.{suffix}"
        with destination.open("xb") as stream:
            subprocess.run(
                ["gh", "api", f"{ACTIONS_API}/artifacts/{artifact_id}/zip"],
                stdout=stream, timeout=180, check=True,
            )
        assert file_hash(destination) == digest, "Downloaded artifact digest mismatch"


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
    tag = f"myapi-smoke-fixture:bun-full-{PREVIOUS.run}-1"
    result = subprocess.run(
        ["docker", "run", "--rm", "-i", "--pull", "never", "--network", f"container:{instance}",
         "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
         "--mount", f"type=bind,src={harness},dst=/rehearse.mjs,readonly",
         "--entrypoint", "bun", tag, "/rehearse.mjs", mode],
        input=json.dumps(credentials), capture_output=True, text=True, timeout=45,
    )
    if result.returncode != 0:
        raise AssertionError(f"Monitoring fixture {mode} failed: {result.stderr}")
    return json.loads(result.stdout)


def rehearsal(root, old_id, new_id):
    live = root / "live"
    live.mkdir()
    db = live / "my-api.db"
    backup = root / "precutover.db"
    secret = secrets.token_hex(32)
    previous_version = "0.2.0-beta.78"
    candidate_version = "0.2.0-beta.79"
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

    return {
        "version": candidate_version, "previous_version": previous_version,
        "edition": "full", "network": "none", "sqlite_journal_mode": "wal",
        "old_service_exited_before_backup": True, "sqlite_files_unused_at_cutover": True,
        "unclosed_readonly_connection_blocked_after_transaction": True,
        "sqlite_files_unused_after_backup_and_verification": True,
        "configuration_and_switches_preserved": len(expected_options),
        "integrity_and_foreign_keys_checked": ["original", "offline backup", "upgraded", "WAL backup"],
        "backup_includes_uncheckpointed_wal_write": True,
        "live_monitor": monitor, "late_charge_occurrences_per_database": 1,
        "final_accounting": expected["totals"], "stop_to_healthy_seconds": stop_to_healthy,
        "rejected_cutover_gates": rejected,
    }


def main():
    assert os.environ.get("GITHUB_ACTIONS") == "true"
    assert os.environ.get("GITHUB_REPOSITORY") == "ForceMind/MyAPI"
    assert os.environ.get("GITHUB_REF") == "refs/heads/dev"
    root = Path(os.environ["RUNNER_TEMP"]).resolve() / "beta79-full-cutover"
    root.mkdir(mode=0o700)

    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    engine = {
        "version": info["ServerVersion"], "storage_driver": info["Driver"],
        "storage_type": dict(info["DriverStatus"]).get("driver-type"),
        "cgroup_version": info["CgroupVersion"],
    }
    assert (info["OSType"], info["Architecture"], engine["cgroup_version"]) == ("linux", "x86_64", "2")
    assert (engine["storage_driver"], engine["storage_type"]) == ("overlayfs", "io.containerd.snapshotter.v1")
    assert info["OomKillDisable"] is False

    download_bundle(root, PREVIOUS, "2faf09c13c5774787a34c9b5fcb05def998d219b", ".github/workflows/beta78-full-cutover.yml", "push")
    download_bundle(root, CANDIDATE, "5b0b9e34b7b1ae728bce96d37661e6743e075693", ".github/workflows/docker-smoke.yml", "workflow_dispatch")
    os.environ.pop("GH_TOKEN", None)
    previous = verify_image(root, PREVIOUS)
    candidate = verify_image(root, CANDIDATE)
    old_id = previous["archive_oci_manifest_and_loaded_image_id"]
    new_id = candidate["archive_oci_manifest_and_loaded_image_id"]
    assert old_id == PREVIOUS_OCI, "Baseline OCI differs from the prior production receipt"
    assert old_id != new_id, "The images must be distinguished by their OCI identity"

    report = {
        "docker_engine": engine, "previous": previous, "candidate": candidate,
        "workflow_sha": os.environ["GITHUB_SHA"], "rehearsal_attempt": os.environ["GITHUB_RUN_ATTEMPT"],
        "producer_attempt": "1", "browser": "not_run", "production_touched": False, "model_requests": 0,
        **rehearsal(root, old_id, new_id),
    }
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a", encoding="utf-8") as output:
        output.write("## Full containerd cutover rehearsal\n\n" + rendered)


if __name__ == "__main__":
    main()
