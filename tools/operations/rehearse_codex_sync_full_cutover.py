"""Rehearse the relay candidate against the pinned historical Full image."""

from contextlib import ExitStack
import json
import os
from pathlib import Path
import secrets
import subprocess

from rehearse_beta69_sqlite_cutover import Bundle, SQLITE_ENV, cutover, verify_image
from rehearse_beta79_full_cutover import download_bundle
from rehearse_chat_timing_full_cutover import VERSION, rehearse, rehearse_active_stream


IN_SERVICE_OCI = "sha256:57a78d30efc033f6d9bfb71dbb1bb7b31c1405a75acbe5d2b18035379215a98e"
IN_SERVICE = Bundle(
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

CANDIDATE = Bundle(
    version="relay-269be52",
    artifact=16798810874,
    build_record=16798745936,
    run="49365549881",
    source="269be5290039b195d9e79bc8d20feb561eb30fb5",
    tree="6deda83359eae183c3c1ead7b767f3800b9e73ec",
    zip_hash="5f5ab4d7a397c250a2234095737a6aad271709afe1b2be2ecd484b286e82ba0d",
    record_hash="39fb5887afec7e2ce0d049abe560473c651b7e356e553996f0fee9a58f2a7bec",
    bundle_manifest_hash="4d27dd2fa68c7f670f9d7cee19f368a5d57c84aaabd1bd4b52822ee61f36c736",
    buildx_manifest="sha256:41efc279ca6c441b9db3de75a9217e66c2c1ce5b2357ff5f33185181a1bca8f0",
    config="sha256:b037213c1efe222a776f6f900ee28ada82ff5b8a7869b50d76290f28127808f4",
)


def rehearse_bridge_isolation(root, old_image, new_image):
    """Verify the host firewall across a change of container IP on the same bridge."""
    table = "myapi_codex_cutover_test"
    network, bridge = "myapi-codex-cutover", "myapi-cutover"
    namespace, host_link, peer_link = "myapi-cutover-client", "myapi-guard-in", "myapi-guard-p"
    host_origin = "127.0.0.1"
    data = root / "bridge-isolation"
    data.mkdir(mode=0o700)
    session_secret = secrets.token_hex(32)
    docker = cutover.docker

    def run(*command, check=True, input_text=None):
        return subprocess.run(
            command, input=input_text, capture_output=True, text=True, timeout=15, check=check,
        )

    def probe(address, forwarded=False):
        prefix = ("sudo", "-n", "ip", "netns", "exec", namespace) if forwarded else ()
        return run(
            *prefix, "curl", "--noproxy", "*", "--fail", "--max-time", "4",
            "--silent", "--show-error", f"http://{address}:3000/api/status", check=False,
        )

    def counter(chain):
        result = run("sudo", "-n", "nft", "-j", "list", "chain", "inet", table, chain)
        items = json.loads(result.stdout)["nftables"]
        [packets] = [expr["counter"]["packets"] for item in items for expr in item.get("rule", {}).get("expr", ())
                     if "counter" in expr]
        return packets

    def create(image, address, restart):
        return docker(
            "create", "--pull", "never", "--network", network, "--ip", address,
            "--platform", "linux/amd64", "--publish", "127.0.0.1:3000:3000",
            "--restart", restart, "--user", f"{os.getuid()}:{os.getgid()}",
            "--env", SQLITE_ENV, "--env", "SESSION_SECRET",
            "--mount", f"type=bind,src={data},dst=/data", image,
            env={**os.environ, "SESSION_SECRET": session_secret},
        )

    def inspect(instance):
        return json.loads(docker("inspect", "--format", "{{json .}}", instance))

    def confirm_only_target_on_bridge(instance):
        [configured] = json.loads(docker("network", "inspect", network))
        assert configured["Options"]["com.docker.network.bridge.name"] == bridge and not configured["EnableIPv6"]
        assert list(configured["Containers"]) == [instance], "The protected bridge is not exclusive"

    def assert_blocked(address):
        before = counter("host_output"), counter("forwarded")
        for target in (host_origin, address):
            assert probe(target).returncode != 0, f"Host request still reaches {target}"
        assert probe(address, forwarded=True).returncode != 0, "Routed request still reaches the app"
        assert counter("host_output") >= before[0] + 2, "Host probes did not reach the firewall"
        assert counter("forwarded") > before[1], "Forwarded probe did not reach the firewall"

    rules = f'''add table inet {table}
add chain inet {table} host_output {{ type filter hook output priority -10; policy accept; }}
add chain inet {table} forwarded {{ type filter hook forward priority -10; policy accept; }}
add rule inet {table} host_output oifname "{bridge}" tcp dport 3000 counter reject with tcp reset
add rule inet {table} forwarded oifname "{bridge}" tcp dport 3000 counter reject with tcp reset
'''
    with ExitStack() as cleanup:
        run("sudo", "-n", "ip", "netns", "add", namespace)
        cleanup.callback(run, "sudo", "-n", "ip", "netns", "delete", namespace, check=False)
        run("sudo", "-n", "ip", "link", "add", host_link, "type", "veth", "peer", "name", peer_link)
        cleanup.callback(run, "sudo", "-n", "ip", "link", "delete", host_link, check=False)
        run("sudo", "-n", "ip", "link", "set", peer_link, "netns", namespace)
        run("sudo", "-n", "ip", "addr", "add", "198.18.42.1/30", "dev", host_link)
        run("sudo", "-n", "ip", "link", "set", host_link, "up")
        client = ("sudo", "-n", "ip", "netns", "exec", namespace)
        run(*client, "ip", "addr", "add", "198.18.42.2/30", "dev", peer_link)
        run(*client, "ip", "link", "set", "lo", "up")
        run(*client, "ip", "link", "set", peer_link, "up")
        run(*client, "ip", "route", "add", "default", "via", "198.18.42.1")
        assert run("sysctl", "-n", "net.ipv4.ip_forward").stdout.strip() == "1"
        # Allow the one synthetic routed source to reach the published port before
        # testing our guard, instead of relying on Docker's own default drop.
        docker(
            "network", "create", "--subnet", "198.18.41.0/24",
            "--opt", f"com.docker.network.bridge.name={bridge}",
            "--opt", f"com.docker.network.bridge.trusted_host_interfaces={host_link}", network,
        )
        cleanup.callback(docker, "network", "rm", network)

        old_ip, new_ip = "198.18.41.10", "198.18.41.11"
        old = create(old_image, old_ip, "unless-stopped")
        cleanup.callback(docker, "container", "rm", "--force", old)
        cutover.start_and_read_status(old, VERSION)
        confirm_only_target_on_bridge(old)
        assert all(probe(target).returncode == 0 for target in (host_origin, old_ip))
        before_guard = probe(old_ip, forwarded=True)
        assert before_guard.returncode == 0, f"Routed fixture is unreachable before isolation: {before_guard.stderr}"

        run("sudo", "-n", "nft", "-c", "-f", "-", input_text=rules)
        run("sudo", "-n", "nft", "-f", "-", input_text=rules)
        cleanup.callback(run, "sudo", "-n", "nft", "delete", "table", "inet", table, check=False)
        assert_blocked(old_ip)

        docker("stop", "--time", "30", old)
        assert inspect(old)["State"]["ExitCode"] == 0
        candidate = create(new_image, new_ip, "no")
        cleanup.callback(docker, "container", "rm", "--force", candidate)
        cutover.start_and_read_status(candidate, VERSION)  # Health probe runs inside the container.
        confirm_only_target_on_bridge(candidate)
        parked = inspect(candidate)
        assert parked["Image"] == parked["ImageManifestDescriptor"]["digest"] == new_image
        assert parked["HostConfig"]["RestartPolicy"]["Name"] == "no"
        assert parked["HostConfig"]["PortBindings"] == inspect(old)["HostConfig"]["PortBindings"]
        assert not any(entry.startswith("MYAPI_CODEX_SYNC_SOCKET=") for entry in parked["Config"]["Env"])
        assert_blocked(new_ip)
        host_hits, forwarded_hits = counter("host_output"), counter("forwarded")

        run("sudo", "-n", "nft", "delete", "table", "inet", table)
        assert all(probe(target).returncode == 0 for target in (host_origin, new_ip))
        after_guard = probe(new_ip, forwarded=True)
        assert after_guard.returncode == 0, f"Routed fixture is unreachable after removal: {after_guard.stderr}"
        docker("update", "--restart", "unless-stopped", candidate)
        restored = inspect(candidate)
        assert restored["HostConfig"]["RestartPolicy"]["Name"] == "unless-stopped"
        assert restored["HostConfig"]["PortBindings"] == parked["HostConfig"]["PortBindings"]
        assert restored["Image"] == parked["Image"]
        for key in ("Pid", "StartedAt"):
            assert restored["State"][key] == parked["State"][key]
        assert probe(host_origin).returncode == 0

    return {
        "address_changed": True,
        "inside_health_during_isolation": True,
        "host_rejected_packets": host_hits,
        "forwarded_rejected_packets": forwarded_hits,
        "isolation_removed": True,
        "health_after_removal": True,
        "original_restart_policy_restored_without_restart": True,
    }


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
        "bridge_isolation": rehearse_bridge_isolation(root, old_id, new_id),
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
