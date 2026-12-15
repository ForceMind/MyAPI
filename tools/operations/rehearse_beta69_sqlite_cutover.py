"""Qualify the original beta.67 and beta.69 Full images on a disposable Actions runner."""

import contextlib
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import sqlite3
import tarfile
import time
import zipfile

import rehearse_beta67_sqlite_cutover as cutover


OCI_MANIFEST = "application/vnd.oci.image.manifest.v1+json"
PLATFORM = "linux/amd64"
BUN_FIXTURE = "oven/bun:1@sha256:0733e50325078969732ebe3b15ce4c4be5082f18c4ac1a0f0ca4839c2e4e42a7"
BUN_CONFIG = "sha256:d62d32ae5b2f0f1530043a409f2891dbe71ba133d4b0b690cfcbda8f5ec3657f"
SQLITE_ENV = "SQLITE_PATH=/data/my-api.db"
OPTIONS = {
    "SystemName": "MyAPI cutover fixture",
    "RegisterEnabled": "false",
    "PasswordRegisterEnabled": "false",
}
STATUS_OPTIONS = {
    "system_name": OPTIONS["SystemName"],
    "register_enabled": False,
    "password_register_enabled": False,
}


@dataclass(frozen=True)
class Bundle:
    version: str
    artifact: int
    build_record: int
    run: str
    source: str
    tree: str
    zip_hash: str
    record_hash: str
    bundle_manifest_hash: str
    buildx_manifest: str
    config: str
    personal: bool = False

    @property
    def tag(self):
        return f"myapi:smoke-full-{self.source}"


OLD = Bundle(
    "beta67", 15018789555, 15019413468, "45610270551",
    "ed419430cbded84678057d17b1d79e083323002c", "e82528a6b8c7834dea1b6a4afd041b0dec1275d8",
    "50d0210928d75243841e3c84e98d501c89f3aea06ad08ea955f31bb4a7a651ae",
    "4796287d79096442e56110f0642a4306f4df58d0825c8cdd77f0969a3d69fa3f",
    "1485236d42529db976f2cf2847bd5507e30eea5ed1a43adf7fd154d772e56585",
    "sha256:973af7921bfa0e87c6cf47ec71754cb7e322511c7f44b0c7cd0eedb8eee50100",
    "sha256:b94f36c7392e6e74fceecf1b12243babb11079cc3d543935e251ef3b70321f43",
)
NEW = Bundle(
    "beta69", 15266091479, 15265527181, "46150815366",
    "93e3ee1f1f04e97ca05eea956a9eef2273c07985", "ba88ad5d3c11703887202e72231a3a32f79a4e28",
    "241602f09f5a30f3314b130b57c1aa0a2dc2a025cd083a22f9b05c5cde2b2c9a",
    "30b2bccddad789a4f9f5610107fa08fb1078354fb176a6a24fafacfa3700a382",
    "7d62a1bd3e6fbb5524d46b25abdb4eec26cd3016d343c2c46f4bb0fa3dcf377c",
    "sha256:149a58336332ab9d08f443d90526bdec25c63617869f5340368fc3afe5cc34a5",
    "sha256:51bba586c98a33eeac4e90a1bf826b0c1a4b2df6f8236b4e248f0b11db826b5d",
)


def blob_path(digest):
    assert re.fullmatch(r"sha256:[0-9a-f]{64}", digest), "Invalid OCI digest"
    return f"blobs/sha256/{digest[7:]}"


def member(archive, path):
    entries = [entry for entry in archive.getmembers() if entry.name.removeprefix("./") == path]
    assert len(entries) == 1 and entries[0].isfile(), f"Expected a unique regular TAR member {path}"
    return archive.extractfile(entries[0]), entries[0].size


def json_member(archive, path):
    stream, size = member(archive, path)
    with stream:
        assert size <= 1_048_576, "OCI metadata is too large"
        raw = stream.read()
    return raw, json.loads(raw)


def file_hash(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def verify_layer(archive, descriptor):
    stream, size = member(archive, blob_path(descriptor["digest"]))
    with stream:
        assert size == descriptor["size"], "OCI layer size mismatch"
        assert hashlib.file_digest(stream, "sha256").hexdigest() == descriptor["digest"][7:], "OCI layer digest mismatch"


def verify_image(root, bundle):
    print(f"Verifying {bundle.version} archive {bundle.artifact}")
    zip_path = root / f"{bundle.version}.zip"
    record_path = root / f"{bundle.version}.dockerbuild"
    tar_path = root / f"{bundle.version}.tar"
    assert file_hash(zip_path) == bundle.zip_hash, "Artifact ZIP digest mismatch"
    assert file_hash(record_path) == bundle.record_hash, "Build record ZIP digest mismatch"
    with zipfile.ZipFile(zip_path) as zipped:
        assert sorted(zipped.namelist()) == ["images.tar", "manifest.json"]
        assert zipped.getinfo("manifest.json").file_size <= 16384
        metadata = zipped.read("manifest.json")
        assert hashlib.sha256(metadata).hexdigest() == bundle.bundle_manifest_hash, "Bundle manifest digest mismatch"
        manifest = json.loads(metadata)
        expected = {
            "schemaVersion": 1, "sourceSha": bundle.source, "headSha": bundle.source,
            "treeSha": bundle.tree, "runId": bundle.run, "producerAttempt": "1",
            "edition": "full", "personal": "1" if bundle.personal else "0", "platform": PLATFORM,
        }
        assert all(manifest[key] == value for key, value in expected.items()), "Bundle provenance mismatch"
        inventory = [
            {"role": "app", "tag": bundle.tag, "id": bundle.config, "registryRef": None},
            {"role": "bun", "tag": f"myapi-smoke-fixture:bun-full-{bundle.run}-1",
             "id": BUN_CONFIG, "registryRef": BUN_FIXTURE},
        ]
        if bundle.personal:
            inventory.append({
                "role": "redis", "tag": f"myapi-smoke-fixture:redis-full-{bundle.run}-1",
                "id": "sha256:f84b0c4678011602b9b98c227a4dcd5468bf8b088b02fdd4165cb7758bad8058",
                "registryRef": "redis:7-alpine@sha256:858f009f9709ce576febc734aa78b8f6d624b82571f9ddb6bda4377c833b3499",
            })
        assert manifest["images"] == inventory, "Full bundle image inventory differs"
        tar_info = manifest["tar"]
        assert tar_info["file"] == "images.tar"
        assert 0 < zipped.getinfo("images.tar").file_size == tar_info["bytes"] <= 8 * 1024**3
        with zipped.open("images.tar") as source, tar_path.open("xb") as target:
            shutil.copyfileobj(source, target)
    assert file_hash(tar_path) == tar_info["sha256"], "Image TAR digest mismatch"

    with tarfile.open(tar_path, "r:") as archive:
        _, index = json_member(archive, "index.json")
        _, legacy = json_member(archive, "manifest.json")
        [descriptor] = [
            item for item in index["manifests"]
            if item.get("annotations", {}).get("io.containerd.image.name", "")
            .removeprefix("docker.io/library/") == bundle.tag
        ]
        saved_digest = descriptor["digest"]
        saved_raw, saved = json_member(archive, blob_path(saved_digest))
        assert descriptor["mediaType"] == saved["mediaType"] == OCI_MANIFEST
        assert descriptor["size"] == len(saved_raw) and saved_digest[7:] == hashlib.sha256(saved_raw).hexdigest()
        config_raw, config = json_member(archive, blob_path(bundle.config))
        assert saved["config"]["size"] == len(config_raw)
        assert saved["config"]["digest"] == bundle.config == "sha256:" + hashlib.sha256(config_raw).hexdigest()
        assert (config["os"], config["architecture"]) == ("linux", "amd64")
        labels = config["config"]["Labels"]
        assert [labels[f"io.myapi.smoke.{key}"] for key in ("source", "head", "tree")] == [bundle.source, bundle.source, bundle.tree]
        assert labels["io.myapi.edition"] == "full"
        [app] = [row for row in legacy if bundle.tag in (row["RepoTags"] or [])]
        assert app["Config"] == blob_path(bundle.config)
        layers = saved["layers"]
        diff_ids = config["rootfs"]["diff_ids"]
        assert len(layers) == len(diff_ids) == len(app["Layers"]) == 5, "RootFS layer count mismatch"
        for layer, diff_id, path in zip(layers, diff_ids, app["Layers"], strict=True):
            verify_layer(archive, layer)
            assert path == blob_path(diff_id), "Docker layer is not the expected DiffID"
            stream, _ = member(archive, path)
            with stream:
                assert hashlib.file_digest(stream, "sha256").hexdigest() == diff_id[7:], "RootFS DiffID mismatch"

    with tarfile.open(record_path, "r:gz") as record:
        buildx_raw, buildx = json_member(record, blob_path(bundle.buildx_manifest))
    assert bundle.buildx_manifest[7:] == hashlib.sha256(buildx_raw).hexdigest(), "Buildx manifest digest mismatch"
    assert buildx["mediaType"] == OCI_MANIFEST
    assert buildx["config"]["digest"] == bundle.config and buildx["config"]["size"] == len(config_raw)
    assert len(buildx["layers"]) == len(diff_ids)

    docker = cutover.docker
    assert not docker("image", "ls", "--quiet", "--no-trunc", "--filter", f"reference={bundle.tag}"), "Tag already exists"
    print(docker("image", "load", "--platform", PLATFORM, "--input", str(tar_path)))
    loaded = json.loads(docker("image", "inspect", "--platform", PLATFORM, "--format", "{{json .}}", bundle.tag))
    assert (loaded["Os"], loaded["Architecture"]) == ("linux", "amd64")
    assert loaded["Id"] == loaded["Descriptor"]["digest"] == saved_digest, "Loaded OCI image differs from archive"
    assert loaded["Descriptor"]["mediaType"] == OCI_MANIFEST and loaded["Descriptor"]["size"] == len(saved_raw)
    assert bundle.tag in loaded["RepoTags"]
    assert loaded["Config"] == config["config"] and loaded["RootFS"] == {"Type": "layers", "Layers": diff_ids}
    loaded_tar = root / f"{bundle.version}-loaded.tar"
    docker("image", "save", "--platform", PLATFORM, "--output", str(loaded_tar), bundle.tag)
    with tarfile.open(loaded_tar, "r:") as reexported:
        assert json_member(reexported, blob_path(saved_digest))[0] == saved_raw
        assert json_member(reexported, blob_path(bundle.config))[0] == config_raw
        for layer in layers:
            verify_layer(reexported, layer)
    image = {
        "artifact": bundle.artifact, "build_record": bundle.build_record, "version": bundle.version,
        "run": bundle.run, "tree": bundle.tree, "source": bundle.source, "tag": bundle.tag,
        "zip_sha256": bundle.zip_hash, "tar_sha256": tar_info["sha256"],
        "bundle_manifest_sha256": bundle.bundle_manifest_hash, "buildx_oci_manifest": bundle.buildx_manifest,
        "archive_oci_manifest_and_loaded_image_id": saved_digest, "config_digest": bundle.config,
        "ordered_diff_ids": diff_ids,
    }
    print(json.dumps(image))
    return image


@contextlib.contextmanager
def create_container(image, data, session_secret, *, chat_timing=False, fixture_env=None):
    fixture_env = fixture_env or {}
    assert all(k == "CHANNEL_QUOTA_IDENTITY_KEYS" or k.startswith("MYAPI_CODEX_") for k in fixture_env)
    fixture_args = [arg for key in fixture_env for arg in ("--env", key)]
    timing_env = ["--env", "MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED=true"] if chat_timing else []
    instance = cutover.docker(
        "create", "--pull", "never", "--network", "none", "--platform", PLATFORM,
        "--user", f"{os.getuid()}:{os.getgid()}", "--env", SQLITE_ENV, "--env", "TZ=UTC",
        "--env", "SESSION_SECRET", *timing_env, *fixture_args, "--mount", f"type=bind,src={data},dst=/data", image,
        env={**os.environ, **fixture_env, "SESSION_SECRET": session_secret},
    )
    try:
        inspected = json.loads(cutover.docker("inspect", "--format", "{{json .}}", instance))
        assert inspected["Image"] == inspected["ImageManifestDescriptor"]["digest"] == image
        assert inspected["HostConfig"]["NetworkMode"] == "none"
        assert inspected["HostConfig"]["OomKillDisable"] is False
        [mount] = [item for item in inspected["Mounts"] if item["Destination"] == "/data"]
        assert mount["Type"] == "bind" and mount["Source"] == str(data) and mount["RW"] is True
        return_env = {key: value for key, value in (item.split("=", 1) for item in inspected["Config"]["Env"])}
        assert all(return_env[key] == value for key, value in fixture_env.items())
        assert return_env["SESSION_SECRET"] == session_secret, "Session setting differs from requested value"
        if chat_timing:
            assert return_env["MYAPI_CHAT_FIRST_OUTPUT_TIMING_ENABLED"] == "true"
        assert return_env["SQLITE_PATH"] == SQLITE_ENV.split("=", 1)[1] and return_env["TZ"] == "UTC"
        assert all(key not in return_env for key in ("SQL_DSN", "LOG_SQL_DSN", "SQL_MAX_OPEN_CONNS", "SQL_MAX_IDLE_CONNS"))
        yield instance
    finally:
        cutover.docker("container", "rm", "--force", instance)


def check_database(path, expected, expected_options=None):
    assert cutover.accounting_snapshot(path) == expected, "Accounting differs from the fixture baseline"
    with cutover.read_database(path) as connection:
        assert connection.execute("PRAGMA integrity_check").fetchall() == [("ok",)], "SQLite integrity check failed"
        options = dict(connection.execute("SELECT key, value FROM options"))
        assert all(options.get(key) == value for key, value in OPTIONS.items()), "Fixture options differ"
        if expected_options is not None:
            assert options == expected_options, "Persisted options differ from the beta.67 snapshot"
        return options


def check_runtime_options(instance, image):
    inspected = json.loads(cutover.docker("inspect", "--format", "{{json .}}", instance))
    assert inspected["State"]["Running"] is True and inspected["Image"] == image
    assert inspected["HostConfig"]["OomKillDisable"] is None
    status = json.loads(cutover.docker("exec", instance, "wget", "-T", "5", "-qO-", "http://127.0.0.1:3000/api/status"))
    assert all(status["data"][key] == value for key, value in STATUS_OPTIONS.items()), "Runtime options differ"


def check_wal_backup(path, backup, expected, expected_options):
    with contextlib.closing(sqlite3.connect(path)) as writer:
        assert writer.execute("PRAGMA journal_mode").fetchone() == ("wal",), "Candidate did not enable WAL"
        writer.execute("PRAGMA wal_autocheckpoint=0")
        with writer:
            writer.execute("UPDATE rehearsal_btree SET value = 'wal-only marker'")
        with contextlib.closing(sqlite3.connect(path.as_uri() + "?mode=ro&immutable=1", uri=True)) as main_file:
            assert main_file.execute("SELECT value FROM rehearsal_btree").fetchone() == ("fixture",), "Marker already checkpointed"
        cutover.create_backup(path, backup)
        with cutover.read_database(backup) as isolated:
            assert isolated.execute("SELECT value FROM rehearsal_btree").fetchone() == ("wal-only marker",)
        check_database(backup, expected, expected_options)


def rehearse(root, old_image, new_image):
    live = root / "live"
    live.mkdir()
    path = live / "my-api.db"
    backup = root / "precutover.db"
    session_secret = secrets.token_hex(32)
    old_id = old_image["archive_oci_manifest_and_loaded_image_id"]
    new_id = new_image["archive_oci_manifest_and_loaded_image_id"]
    expected = cutover.expected_accounting(True)

    with create_container(old_id, live, session_secret) as seed:
        cutover.start_and_read_status(seed, "0.2.0-beta.67")
        ids = cutover.seed_account(path)
        with contextlib.closing(sqlite3.connect(path)) as connection, connection:
            connection.executemany("INSERT INTO options(key, value) VALUES (?, ?)", OPTIONS.items())
        cutover.record_charge(path, ids, cutover.OLD_CHARGE, 17)
        cutover.docker("stop", "--time", "30", seed)
        assert cutover.docker_state(seed)["ExitCode"] == 0

    with create_container(old_id, live, session_secret) as old, create_container(new_id, live, session_secret) as candidate:
        cutover.start_and_read_status(old, "0.2.0-beta.67")
        check_runtime_options(old, old_id)
        cutover.assert_unstarted(candidate)
        expected_options = check_database(path, cutover.expected_accounting(False))
        cutover.record_charge(path, ids, cutover.LATE_CHARGE, 29)
        stop_started = time.monotonic()
        cutover.docker("stop", "--time", "30", old)
        old_state = cutover.docker_state(old)
        assert old_state["Status"] == "exited" and old_state["ExitCode"] == 0, "Old service did not exit cleanly"
        cutover.assert_unstarted(candidate)
        cutover.pass_cutover_gate(path, backup, expected)
        check_database(path, expected, expected_options)
        check_database(backup, expected, expected_options)
        start_allowed = time.monotonic()
        cutover.start_and_read_status(candidate, "0.2.0-beta.69")
        healthy = time.monotonic()
        check_runtime_options(candidate, new_id)
        assert not cutover.docker_state(old)["Running"]
        check_database(path, expected, expected_options)
        check_wal_backup(path, root / "candidate-wal-backup.db", expected, expected_options)

    rejected = []
    for reason in ("database_locked", "integrity", "foreign_keys", "accounting"):
        fixture = root / reason
        fixture.mkdir()
        rejected_db = fixture / path.name
        rejected_backup = root / f"{reason}-backup.db"
        cutover.create_backup(backup, rejected_db)
        with create_container(new_id, fixture, session_secret) as candidate:
            if reason == "integrity":
                cutover.damage_btree(rejected_db)
            if reason == "foreign_keys":
                cutover.violate_foreign_key(rejected_db)
            scope = cutover.exclusive_writer(rejected_db) if reason == "database_locked" else contextlib.nullcontext()
            with scope:
                try:
                    cutover.pass_cutover_gate(
                        rejected_db, rejected_backup, cutover.expected_accounting(reason != "accounting"), timeout=1,
                    )
                except cutover.GateFailure as error:
                    assert str(error) == reason, (reason, str(error))
                else:
                    raise AssertionError(f"{reason} did not block the database gate")
            cutover.assert_unstarted(candidate)
            assert not rejected_backup.exists()
        rejected.append(reason)
        print(f"Rejected {reason} before candidate startup")

    return {
        "runtime": "0.2.0-beta.69 Full", "snapshot": "synthetic", "network": "none", "sqlite_journal_mode": "wal",
        "verified_options": STATUS_OPTIONS, "preserved_option_rows": len(expected_options),
        "preserved_sqlite_path": "/data/my-api.db", "preserved_session_and_timezone_environment": True,
        "accounting": {"rows_before_precheck": 1, "rows_after_upgrade": expected["totals"][0],
                       "final_quota_total": expected["totals"][1],
                       "late_charge_occurrences_per_final_database": 1},
        "integrity_and_foreign_keys_checked": ["original", "precutover backup", "upgraded", "WAL backup"],
        "backup_includes_uncheckpointed_wal_write": True,
        "stop_to_start_permission_seconds": round(start_allowed - stop_started, 3),
        "stop_to_healthy_seconds": round(healthy - stop_started, 3), "rejected_cutover_gates": rejected,
    }


def main():
    root = Path(os.environ["RUNNER_TEMP"]).resolve() / "beta69-cutover"
    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    engine = {
        "version": info["ServerVersion"], "storage_driver": info["Driver"],
        "storage_type": dict(info["DriverStatus"]).get("driver-type"), "cgroup_version": info["CgroupVersion"],
    }
    print(json.dumps({"docker_engine": engine}))
    assert (info["OSType"], info["Architecture"], engine["cgroup_version"]) == ("linux", "x86_64", "2")
    assert (engine["storage_driver"], engine["storage_type"]) == ("overlayfs", "io.containerd.snapshotter.v1")
    assert info["OomKillDisable"] is False
    old_image = verify_image(root, OLD)
    new_image = verify_image(root, NEW)
    report = {"docker_engine": engine, "previous": old_image, "candidate": new_image, "cutover": rehearse(root, old_image, new_image)}
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a", encoding="utf-8") as output:
        output.write(f"## beta.67 → beta.69 Full containerd rehearsal\n\n```json\n{rendered}```\n")


if __name__ == "__main__":
    main()
