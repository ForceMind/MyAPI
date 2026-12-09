"""Rehearse the Codex sync candidate against the Full image in service."""

import json
import os
from pathlib import Path

from rehearse_admission_full_cutover import CANDIDATE as IN_SERVICE
from rehearse_beta69_sqlite_cutover import Bundle, cutover, verify_image
from rehearse_beta79_full_cutover import download_bundle
from rehearse_chat_timing_full_cutover import rehearse, rehearse_active_stream


IN_SERVICE_OCI = "sha256:05aaea420faf6fed0d3f8b73bfb3a08881797b9dc578a494d52b82f1edac7af3"
CANDIDATE = Bundle(
    version="codex-sync",
    artifact=16255207667,
    build_record=16255043105,
    run="48244071079",
    source="d14371a30b95fcac14688e240e134e13dee38ce2",
    tree="bdfb7cdbd940ddc7be7a1a447be9b00cd02181e0",
    zip_hash="cd2e408d97b06c518490f62652c803e849ffc92173cd8707020b2a30e6a0a746",
    record_hash="6594d64ddf9bd5d3dd38287d555f1b698bf8c2999593fa818cbdc25aee40709b",
    bundle_manifest_hash="1958faa97eb3f746b69f809066b3e98d4778c88d8d0a9200007f92e756926aa1",
    buildx_manifest="sha256:3b32a15dc46e35f90cdda76e032f37e4f08904d7c735e8ce2f0b34b3c3280d61",
    config="sha256:912d581bbed92e830cdeca5232022d44180dbad87f189813bcaf79fc5f7a87b9",
)


def main():
    assert os.environ["GITHUB_ACTIONS"] == "true"
    assert os.environ["GITHUB_REPOSITORY"] == "ForceMind/MyAPI"
    assert os.environ["GITHUB_REF"] == "refs/heads/dev"
    assert not os.environ.get("MYAPI_CODEX_SYNC_SOCKET")
    root = Path(os.environ["RUNNER_TEMP"]) / "codex-sync-cutover"
    root.mkdir(mode=0o700)
    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    driver = dict(info["DriverStatus"]).get("driver-type")
    assert (info["OSType"], info["Architecture"], info["Driver"], driver, info["CgroupVersion"]) == (
        "linux", "x86_64", "overlayfs", "io.containerd.snapshotter.v1", "2",
    )

    for bundle in (IN_SERVICE, CANDIDATE):
        download_bundle(root, bundle, bundle.source, ".github/workflows/docker-smoke.yml", "workflow_dispatch")
    os.environ.pop("GH_TOKEN", None)
    old, new = (verify_image(root, bundle) for bundle in (IN_SERVICE, CANDIDATE))
    old_id, new_id = (image["archive_oci_manifest_and_loaded_image_id"] for image in (old, new))
    assert old_id == IN_SERVICE_OCI and new_id != old_id

    report = {
        "workflow_sha": os.environ["GITHUB_SHA"],
        "production_touched": False,
        "real_model_requests": 0,
        "storage_driver": driver,
        "previous": old,
        "candidate": new,
        **rehearse(root, old_id, new_id),
        "active_stream_completed": rehearse_active_stream(root / "completed", old_id, new_id, False),
        "active_stream_timed_out": rehearse_active_stream(root / "timed-out", old_id, new_id, True),
        "pre_drain_completed": rehearse_active_stream(root / "drained", old_id, new_id, False, True),
        "pre_drain_aborted": rehearse_active_stream(root / "aborted", old_id, new_id, True, True),
    }
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    main()
