"""Run only on the disposable dev Actions runner. Never use deployed data."""
import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import stat
import subprocess
import tarfile

from rehearse_beta69_sqlite_cutover import (
    Bundle, OCI_MANIFEST, PLATFORM, blob_path, create_container, cutover,
    file_hash, json_member, verify_image, verify_layer,
)
from rehearse_beta79_full_cutover import download_bundle, require_unused_database
from rehearse_chat_timing_full_cutover import VERSION, rehearse, rehearse_active_stream


OLD = "sha256:f3761a02b846bbdf1d96244689945ffd3e2198fbf0a1c2d9cf6e5b377244c4b5"
CONFIG = "sha256:be8a23a88c358982319adb68023cc932f96e67530ab666c9e7058b379a794ee5"
SOURCE = "de1d7169dd84edb7465c6ef82eb0c985ab81aa27"
CANDIDATE = Bundle(
    version="full-0c868fc", artifact=16858325861, build_record=16858545204, run="49495995857",
    source="0c868fc36b42c06abc0e0e3bc57c04e6ca6f04d8", tree="c853d4ee06a6a51e7f476cfc6a4061934b7b7eb9",
    zip_hash="ff30e3b06022b8a7a067c4154f99ea08de1feedd96ecdf23c9d9c790c11cc412",
    record_hash="1ac804e7fbcaffbf4a6ace22a56fcba01a3c7ebfb36c5b951badd7224cf5440d",
    bundle_manifest_hash="f7c5971602c6bf1bb26b1fec9a4a34cccbbb2b0353207b09bdf1c5523b6c7678",
    buildx_manifest="sha256:2f678bfb412df844cdc008a31d7fd7b6ca7cb78282b88c913e2cb28d4cb35757",
    config="sha256:201d45f87139167d69677e374db4d7127415384eb75c5a91618eb29749706824",
    personal=True,
)


def load_original(path):
    assert file_hash(path) == os.environ["ORIGINAL_SHA256"]
    with tarfile.open(path, "r:gz") as archive:
        _, index = json_member(archive, "index.json")
        [descriptor] = index["manifests"]
        assert descriptor["digest"] == OLD and descriptor["mediaType"] == OCI_MANIFEST
        raw, manifest = json_member(archive, blob_path(OLD))
        assert len(raw) == descriptor["size"] and "sha256:" + hashlib.sha256(raw).hexdigest() == OLD
        assert manifest["config"]["digest"] == CONFIG
        raw, config = json_member(archive, blob_path(CONFIG))
        assert len(raw) == manifest["config"]["size"] and "sha256:" + hashlib.sha256(raw).hexdigest() == CONFIG
        assert config["config"]["Labels"]["org.opencontainers.image.revision"] == SOURCE
        assert (config["os"], config["architecture"]) == ("linux", "amd64")
        assert len(manifest["layers"]) == len(config["rootfs"]["diff_ids"]) == 5
        for layer in manifest["layers"]:
            verify_layer(archive, layer)
    cutover.docker("image", "load", "--platform", PLATFORM, "--input", str(path))
    image = json.loads(cutover.docker("image", "inspect", "--format", "{{json .}}", OLD))
    assert image["Id"] == image["Descriptor"]["digest"] == OLD
    assert image["Config"] == config["config"], "Loaded image configuration differs"
    assert config["rootfs"]["type"] == "layers"
    assert image["RootFS"] == {"Type": "layers", "Layers": config["rootfs"]["diff_ids"]}, "Loaded RootFS differs"
    print("Verified original", OLD, CONFIG, SOURCE)


def verify_private_sync(instance, path):
    assert stat.S_ISSOCK(path.stat().st_mode) and stat.S_IMODE(path.stat().st_mode) == 0o660
    endpoint = "/api/internal/codex-sync/channels/1"
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(5)
        client.connect(str(path))
        client.sendall(f"GET {endpoint} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n".encode())
        with client.makefile("rb") as response:
            assert response.readline().startswith(b"HTTP/1.1 401 ")
            assert b"CODEX_SYNC_KEY_REQUIRED" in response.read()
    result = subprocess.run(["docker", "exec", instance, "wget", "-S", "-O", "/dev/null",
                             "http://127.0.0.1:3000" + endpoint], capture_output=True, timeout=10)
    assert result.returncode != 0 and b"404" in result.stderr, "Public sync route was not hidden"


def verify_rollback(root, new):
    data = root / "accounts"
    data.mkdir(mode=0o700)
    db = data / "my-api.db"
    secret = secrets.token_hex(32)
    private = data / "private"
    private.mkdir(mode=0o700)
    socket_path = private / "sync.sock"
    settings = {
        "CHANNEL_QUOTA_IDENTITY_KEYS": "active:fixture:" + base64.urlsafe_b64encode(secrets.token_bytes(32)).decode().rstrip("="),
        "MYAPI_CODEX_SYNC_SOCKET": "/data/private/sync.sock",
        "MYAPI_CODEX_MIGRATION_ENABLED": "true",
        "MYAPI_CODEX_MIGRATION_SOURCE_INSTANCE_ID": "cutover-source",
        "MYAPI_CODEX_MIGRATION_RECEIPT_TARGET_INSTANCE_ID": "cutover-target",
        "MYAPI_CODEX_MIGRATION_RECEIPT_PUBLIC_KEY": base64.urlsafe_b64encode(secrets.token_bytes(32)).decode().rstrip("="),
    }
    for name, image in (("seed", OLD), ("baseline", OLD), ("upgrade", new), ("rollback", OLD)):
        assert not socket_path.exists()
        with create_container(image, data, secret, fixture_env=settings) as instance:
            cutover.start_and_read_status(instance, VERSION)
            verify_private_sync(instance, socket_path)
            if name == "baseline":
                ids = cutover.seed_account(db)
                cutover.record_charge(db, ids, cutover.OLD_CHARGE, 17)
            elif name == "upgrade":
                assert cutover.accounting_snapshot(db) == cutover.expected_accounting(False)
                cutover.record_charge(db, ids, cutover.LATE_CHARGE, 29)
            elif name == "rollback":
                assert cutover.accounting_snapshot(db) == cutover.expected_accounting(True)
            cutover.docker("stop", "--time", "30", instance)
            assert cutover.docker_state(instance)["ExitCode"] == 0
        require_unused_database(db)
        subprocess.run(["sudo", "-n", "unshare", "--net", "--", "setpriv", "--reuid", str(os.getuid()),
                        "--regid", str(os.getgid()), "--clear-groups", "env", "-i",
                        "GITHUB_ACTIONS=true", "RUNNER_TEMP=" + str(root.parent),
                        "CUTOVER_SEED=" + str(int(name == "seed")),
                        *(f"{key}={value}" for key, value in settings.items()),
                        str(root / "holds.test"), "-test.v", "-test.timeout=60s"], check=True, timeout=90)
        require_unused_database(db)
        if name == "baseline":
            cutover.pass_cutover_gate(db, root / "offline.db", cutover.expected_accounting(False))
        if name in ("upgrade", "rollback"):
            assert cutover.accounting_snapshot(db) == cutover.expected_accounting(True)
        with cutover.read_database(db) as connection:
            assert connection.execute("PRAGMA integrity_check").fetchall() == [("ok",)]
            assert not connection.execute("PRAGMA foreign_key_check").fetchall()
        print(name, "verified private socket, public denial and three account holds")


def main():
    assert os.environ["GITHUB_ACTIONS"] == "true" and os.environ["GITHUB_REPOSITORY"] == "ForceMind/MyAPI"
    assert os.environ["GITHUB_REF"] == "refs/heads/dev" and __debug__
    root = Path(os.environ["RUNNER_TEMP"]) / "full-rollback"
    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    assert (info["OSType"], info["Architecture"], info["Driver"], info["CgroupVersion"]) == ("linux", "x86_64", "overlayfs", "2")
    assert dict(info["DriverStatus"]).get("driver-type") == "io.containerd.snapshotter.v1"
    download_bundle(root, CANDIDATE, CANDIDATE.source, ".github/workflows/docker-smoke.yml", "workflow_dispatch")
    os.environ.pop("GH_TOKEN")
    load_original(root / "image.tar.gz")
    new = verify_image(root, CANDIDATE)["archive_oci_manifest_and_loaded_image_id"]
    assert new != OLD
    verify_rollback(root, new)
    print(json.dumps(rehearse(root, OLD, new)))
    for name, held, drain in (("completed", False, False), ("timeout", True, False),
                              ("drained", False, True), ("aborted", True, True)):
        print(name, json.dumps(rehearse_active_stream(root / name, OLD, new, held, drain)))


if __name__ == "__main__":
    main()
