"""Rehearse the original beta.79 Full and Chat timing bundles on Actions."""
import contextlib
import json
import os
from pathlib import Path
import secrets
import sqlite3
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
    report = {"production_touched": False, "model_requests": 0, "previous": old, "candidate": new,
              "workflow_sha": os.environ["GITHUB_SHA"], "storage_driver": driver,
              **rehearse(root, old_id, new_id)}
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    main()
