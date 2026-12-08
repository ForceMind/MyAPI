"""Verify the exact application admission candidate against the original beta.79 Full."""
import json
import os
from pathlib import Path

from rehearse_beta69_sqlite_cutover import Bundle, cutover, file_hash, verify_image
from rehearse_beta79_full_cutover import download_bundle
from rehearse_chat_timing_full_cutover import BASELINE, BASELINE_OCI, rehearse, rehearse_active_stream

CANDIDATE = Bundle(
    version="application-admission",
    artifact=16153738720,
    build_record=16155475274,
    run="48032199403",
    source="26db5586847971a1b881041b6f94f7bcfa0957fd",
    tree="184c0ee78a35c151bc699b5c1b9b068daf4388be",
    zip_hash="54ee74dee6f93bf57cb730c2ddf046103caa5ff56e1eb4a705646a8130f5ce41",
    record_hash="b42368458bdf7c2da29be85b56b2435e9910a38874cd1621bd4392f3dbeb3ff1",
    bundle_manifest_hash="154f2490e843215811a150266bbd847b45b3a01f3d390043f472b38b72666dc2",
    buildx_manifest="sha256:98adc7f0afe1b66836f3a327dd83a460655a88e26aada136fdcea1131aa25d1f",
    config="sha256:ede5a52db5a8bd05d7ec8dcf3cfad16e40b573f51210774c7fe81607a5483fff",
)
CANDIDATE_TAR = "591ad0c407f813698d7532d2d5dff82d152eed1657fed2a307bd0f62ee61ec8a"


def main():
    assert os.environ["GITHUB_ACTIONS"] == "true"
    assert os.environ["GITHUB_REPOSITORY"] == "ForceMind/MyAPI"
    assert os.environ["GITHUB_REF"] == "refs/heads/dev"
    root = Path(os.environ["RUNNER_TEMP"]) / "admission-cutover"
    root.mkdir(mode=0o700)
    info = json.loads(cutover.docker("info", "--format", "{{json .}}"))
    driver = dict(info["DriverStatus"]).get("driver-type")
    assert (info["OSType"], info["Architecture"], info["Driver"], driver, info["CgroupVersion"]) == (
        "linux", "x86_64", "overlayfs", "io.containerd.snapshotter.v1", "2",
    )
    for bundle in (BASELINE, CANDIDATE):
        download_bundle(root, bundle, bundle.source, ".github/workflows/docker-smoke.yml", "workflow_dispatch")
    os.environ.pop("GH_TOKEN", None)
    old, new = (verify_image(root, bundle) for bundle in (BASELINE, CANDIDATE))
    old_id, new_id = (image["archive_oci_manifest_and_loaded_image_id"] for image in (old, new))
    assert old_id == BASELINE_OCI and new_id != old_id
    assert file_hash(root / f"{CANDIDATE.version}.tar") == CANDIDATE_TAR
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
    }
    rendered = json.dumps(report, indent=2) + "\n"
    print(rendered)
    (root / "report.json").write_text(rendered, encoding="utf-8")


if __name__ == "__main__":
    main()
