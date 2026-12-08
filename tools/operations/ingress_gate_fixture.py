"""Two local origins for the Actions cutover rehearsal. No external traffic."""
import contextlib
import http.client
from pathlib import Path
import socket
import subprocess
import tempfile
import time


class TunnelOrigin(http.client.HTTPConnection):
    """Exercise the HTTP origin leg of a Tunnel without contacting Cloudflare."""

    def __init__(self, path, timeout=10):
        super().__init__("tunnel.example.test", timeout=timeout)
        self.path = str(path)

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self.path)

    def request(self, method, url, body=None, headers=None):
        origin_headers = dict(headers or {}, **{"CF-Connecting-IP": "192.0.2.19"})
        return super().request(method, url, body, origin_headers)


def stop_process(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)


class LocalIngress:
    def __init__(self, binary, directory):
        self.binary = binary
        self.control = str(directory / "control.sock")
        self.data = directory / "data.sock"
        self.tunnel = directory / "tunnel.sock"
        self.port = 19091
        self.snapshot = None

    def command(self, name, *args, expected=0, token=None):
        command = [self.binary, name, "-control-socket", self.control]
        if name != "status":
            state = self.snapshot if token is None else token
            command.extend(["-instance", state["instance"], "-generation", str(state["generation"])])
        result = subprocess.run(command + list(args), capture_output=True, text=True, timeout=12)
        assert result.returncode == expected, (name, result.returncode, result.stderr)
        fields = dict(field.split("=", 1) for field in result.stdout.split())
        assert fields["accepting"] in {"true", "false"}
        return {"instance": fields["instance"], "accepting": fields["accepting"] == "true",
                **{key: int(fields[key]) for key in ("generation", "active", "uncertain")}}

    def set_admission(self, accepting):
        self.snapshot = self.command("open" if accepting else "close")
        assert self.snapshot["accepting"] is accepting
        return self.snapshot["active"]

    def wait_closed(self, seconds, expected=0):
        snapshot = self.command("wait", "-timeout", f"{seconds}s", expected=expected)
        assert snapshot["accepting"] is False and snapshot["uncertain"] == 0
        assert snapshot["active"] == (0 if expected == 0 else 1)

    def wait_idle(self):
        deadline = time.monotonic() + 8
        while True:
            snapshot = self.command("status")
            assert snapshot["uncertain"] == 0
            if snapshot["active"] == 0:
                return
            assert time.monotonic() < deadline, "Request did not finish at the gate"
            time.sleep(0.05)


@contextlib.contextmanager
def start_ingress(binary):
    with contextlib.ExitStack() as stack:
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="gate-", dir="/tmp")))
        ingress = LocalIngress(binary, directory)
        serve = [binary, "serve", "-data-socket", str(ingress.data),
                 "-control-socket", ingress.control, "-upstream", "http://127.0.0.1:3000"]
        # Simulate a restart before either ingress receives traffic. A fresh
        # process cannot accept a control token from the previous process.
        retired = None
        for attempt in range(2):
            gate = subprocess.Popen(serve)
            stack.callback(stop_process, gate)
            deadline = time.monotonic() + 8
            while not Path(ingress.control).is_socket():
                assert gate.poll() is None and time.monotonic() < deadline, "Gate did not start"
                time.sleep(0.05)
            ingress.snapshot = ingress.command("status")
            assert ingress.snapshot["accepting"] is False and ingress.snapshot["active"] == 0
            if attempt == 0:
                retired = ingress.snapshot
                stop_process(gate)
                for path in (Path(ingress.control), ingress.data):
                    path.unlink(missing_ok=True)
        assert retired["instance"] != ingress.snapshot["instance"]
        assert ingress.command("open", expected=1, token=retired) == ingress.snapshot
        previous = ingress.snapshot
        ingress.set_admission(True)
        assert ingress.command("close", expected=1, token=previous) == ingress.snapshot
        conf = directory / "nginx.conf"
        common_location = """
            proxy_http_version 1.1;
            proxy_set_header Host $host;
            proxy_set_header X-Real-IP $remote_addr;
            proxy_set_header X-Forwarded-For $remote_addr;
            proxy_set_header X-Forwarded-Host $host;
            proxy_set_header CF-Connecting-IP "";
            proxy_set_header Forwarded "";
            proxy_set_header Connection "";
            proxy_buffering off;
            proxy_request_buffering off;
            proxy_next_upstream off;
            proxy_read_timeout 150s;
            proxy_pass http://gate;
        """
        conf.write_text(f"""
            daemon off;
            worker_processes 1;
            pid {directory}/nginx.pid;
            error_log stderr warn;
            events {{ worker_connections 64; }}
            http {{
                access_log off;
                client_body_temp_path {directory}/body;
                proxy_temp_path {directory}/proxy;
                fastcgi_temp_path {directory}/fcgi;
                uwsgi_temp_path {directory}/uwsgi;
                scgi_temp_path {directory}/scgi;
                upstream gate {{ server unix:{ingress.data}; keepalive 16; }}
                server {{
                    listen 127.0.0.1:{ingress.port};
                    location / {{
                        proxy_set_header X-Forwarded-Proto $scheme;
                        {common_location}
                    }}
                }}
                server {{
                    listen unix:{ingress.tunnel};
                    server_name tunnel.example.test;
                    keepalive_timeout 0;
                    set_real_ip_from unix:;
                    real_ip_header CF-Connecting-IP;
                    if ($host != tunnel.example.test) {{ return 421; }}
                    if ($remote_addr = 'unix:') {{ return 403; }}
                    location / {{
                        proxy_set_header X-Forwarded-Proto https;
                        {common_location}
                    }}
                }}
            }}
        """, encoding="utf-8")
        nginx = subprocess.Popen(["nginx", "-p", str(directory), "-c", str(conf)])
        stack.callback(stop_process, nginx)
        deadline = time.monotonic() + 8
        while True:
            try:
                with socket.create_connection(("127.0.0.1", ingress.port), timeout=1):
                    break
            except ConnectionRefusedError:
                assert nginx.poll() is None and time.monotonic() < deadline, "Nginx did not start"
                time.sleep(0.05)
        yield ingress
