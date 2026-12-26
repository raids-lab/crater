"""Run the upgrade script with synthetic files and a loopback Kubernetes API."""
import base64
import hashlib
import json
import os
import shutil
from pathlib import Path
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

ROOT = Path(__file__).resolve().parents[1]
ADDRESS = "http://mock"
DIGEST = hashlib.sha256(ADDRESS.encode()).hexdigest()
SOURCE = "crater.raids.io/grafana-config-uid"
TARGET = "crater.raids.io/grafana-address-sha256"
TOKEN = "Bearer glsa_example-42"
HEADER = f'    proxy_set_header Authorization "{TOKEN}";'
MARKER = "crater.raids.io/grafana-migration"


class API(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        assert self.path == "/api/v1/namespaces/test/secrets/crater-grafana-auth"
        assert self.headers["Authorization"] == "Bearer sa-test"
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps(self.server.secret).encode())

    def do_PATCH(self):
        api = self.server
        api.writes += 1
        patch = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        assert patch == {"metadata": {"resourceVersion": "rv1"},
                         "data": {"token": base64.b64encode(TOKEN.encode()).decode()}}
        if api.conflict:
            self.send_error(409)
            return
        api.secret.update(data=patch["data"])
        if not api.drop:
            self.do_GET()


def check_upgrade(directory):
    # Substitute only lookup responses. Never connect to a Kubernetes context.
    chart = directory / "crater"
    shutil.copytree(ROOT / "crater", chart)
    template = chart / "templates/grafana-proxy/migrate-token.yaml"
    source = template.read_text()
    cm = {"metadata": {"uid": "cm1", "annotations": {"meta.helm.sh/release-name": "crater",
                                                      "meta.helm.sh/release-namespace": "default"}},
          "data": {"nginx.conf": "proxy_pass http://mock;\n" + HEADER}}
    pending = {"metadata": {"annotations": {MARKER: "crater", SOURCE: "cm1", TARGET: DIGEST}}, "type": "Opaque"}
    ready = dict(pending, data={"token": "cm90YXRlZA=="})
    for secret, config, expected in [
        ({}, cm, "create"),
        (pending, cm, "resume"),
        (ready, dict(cm, data={"default.conf.template": "proxy_pass http://mock;"}), "skip"),
        (ready, {}, "reject"),
        ({}, {}, "reject"),
        (ready, dict(cm, metadata=dict(cm["metadata"], uid="cm2")), "reject"),
        (ready, dict(cm, data={"nginx.conf": "proxy_pass http://other;"}), "reject"),
        ({}, dict(cm, data={"nginx.conf": "proxy_pass http://other;"}), "reject"),
        (ready, dict(cm, data={"nginx.conf": "proxy_pass http://mock;\nproxy_pass http://mock;"}), "reject"),
        ({"data": {"token": "other"}}, cm, "reject"),
        ({}, {"data": {"nginx.conf": "proxy_pass http://mock;\n" + HEADER}}, "reject"),
        (pending, dict(cm, data={}), "reject"),
    ]:
        template.write_text(source.replace('lookup "v1" "Secret" $ns $name',
                                           'fromJson `' + json.dumps(secret) + '`')
                            .replace('lookup "v1" "ConfigMap" $ns "grafana-proxy-conf"',
                                     'fromJson `' + json.dumps(config) + '`'))
        proc = subprocess.run(["helm", "template", "crater", str(chart), "--is-upgrade",
                               "--set", "grafanaProxy.enable=true,grafanaProxy.address=http://mock,grafanaProxy.token=old-test-value"], capture_output=True, text=True)
        assert "old-test-value" not in proc.stdout + proc.stderr
        assert TOKEN not in proc.stdout + proc.stderr
        if expected == "reject":
            assert proc.returncode != 0 and "grafanaProxy.existingSecretName" in proc.stderr
            continue
        assert proc.returncode == 0, proc.stderr
        assert 'name: "crater-grafana-auth"' in proc.stdout
        if expected in ("create", "resume"):
            for field in ['resourceNames: ["crater-grafana-auth"]', 'verbs: ["get", "patch"]',
                          'helm.sh/hook: pre-upgrade', 'key: nginx.conf', 'result=$(api PATCH)']:
                assert field in proc.stdout
        assert ('kind: Job\n' in proc.stdout) == (expected != "skip")
        assert ('name: crater-grafana-auth\n' in proc.stdout) == (expected == "create")
    print("Grafana upgrade: 12 Helm fixture checks passed")


def run(api, directory):
    for name, value in [("namespace", "test"), ("token", "sa-test")]:
        (directory / name).write_text(value)
    script = (ROOT / "crater/files/migrate-grafana.sh").read_text()
    script = script.replace("/var/run/secrets/kubernetes.io/serviceaccount", str(directory))
    script = script.replace("/legacy/nginx.conf", str(directory / "nginx.conf"))
    script = script.replace("https://kubernetes.default.svc", f"http://127.0.0.1:{api.server_port}")

    def check(header, success, writes, address=ADDRESS):
        (directory / "nginx.conf").write_text(f"proxy_pass {address};\n{header}")
        api.writes = 0
        proc = subprocess.run(["sh", "-ec", script], capture_output=True, timeout=20,
                              env={"PATH": os.environ["PATH"], "RELEASE": "crater", "NO_PROXY": "*",
                                   "CONFIG_UID": "cm1", "UPSTREAM": ADDRESS, "ADDRESS_SHA256": DIGEST})
        assert (proc.returncode == 0) == success, (proc.returncode, proc.stderr)
        assert api.writes == writes
        for value in [TOKEN.encode(), base64.b64encode(TOKEN.encode()), b"sa-test"]:
            assert value not in proc.stderr + proc.stdout

    api.secret = {"metadata": {"annotations": {MARKER: "other", SOURCE: "cm1", TARGET: DIGEST}, "resourceVersion": "rv1"},
                  "type": "Opaque"}
    api.conflict = api.drop = False
    check(HEADER, False, 0)
    api.secret["metadata"]["annotations"][MARKER] = "crater"
    check(HEADER, False, 0, "http://wrong")
    for key in [SOURCE, TARGET]:
        annotations = api.secret["metadata"]["annotations"]
        original = annotations[key]
        annotations[key] = "changed"
        check(HEADER, False, 0)
        annotations[key] = original
    for bad in ["", HEADER.replace(TOKEN, "<MASKED>"), HEADER + "\n" + HEADER]:
        check(bad, False, 0)
    api.conflict = True
    check(HEADER, False, 1)
    api.conflict = False
    check(HEADER, True, 1)
    api.secret["data"]["token"] = "cm90YXRlZA=="
    check(HEADER, True, 0)
    assert api.secret["data"]["token"] == "cm90YXRlZA=="
    del api.secret["data"]
    api.drop = True
    check(HEADER, False, 1)
    check(HEADER, True, 0)
    print("Grafana migration: 12 checks passed")


if __name__ == "__main__":
    with HTTPServer(("127.0.0.1", 0), API) as server, tempfile.TemporaryDirectory() as tmp:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            check_upgrade(Path(tmp))
            run(server, Path(tmp))
        finally:
            server.shutdown()
