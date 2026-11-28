#!/usr/bin/env python3
"""Run real Manticore remote lifecycle tests against isolated, owned containers."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import signal
import socket
import subprocess
import time
import traceback

IMAGES = {
    "6.3.8": "manticoresearch/manticore@sha256:fc7aca25416860848ec52e68bf4e8f8fc0a8d0fe9574bea9a1eccbf7ee2a636e",
    "32.1.3": "manticoresearch/manticore@sha256:f42e2e068e02ed85f468c672554ae6fb23dcff2abe7d588a23187743ee55f24c",
}
LABEL = "nyadb.manticore.lifecycle"


def command(args):
    return subprocess.check_output(args, stderr=subprocess.STDOUT, text=True).strip()


def snapshot(source):
    names = command(["git", "-C", str(source), "ls-files", "--cached", "--others", "--exclude-standard"]).splitlines()
    return {name: hashlib.sha256((source / name).read_bytes()).hexdigest()
            for name in sorted(set(names)) if (source / name).is_file()}


def wait_server(port):
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=1) as sock:
                if len(sock.recv(4)) == 4:
                    return
        except OSError:
            pass
        time.sleep(.2)
    raise RuntimeError("owned native server did not become ready")


def run(args):
    source = args.source.resolve()
    nonce = secrets.token_hex(8)
    directory = args.evidence.resolve() / (args.version + "-" + ("auth-buddy-" if args.buddy else "auth-" if args.auth else "native-") + nonce)
    directory.mkdir(parents=True)
    (directory / "lifecycle").mkdir()
    before = snapshot(source)
    (directory / "source-before.json").write_text(json.dumps(before, indent=2))
    (directory / "runner.py").write_bytes(Path(__file__).read_bytes())
    image = IMAGES[args.version]
    report = {"status": "running", "version": args.version, "image": image, "nonce": nonce,
              "authenticated": args.auth, "buddy_enabled": args.buddy, "product_complete": False}
    containers, endpoints = [], []
    network = client = None
    password = "Aa7!" + secrets.token_hex(20)

    def redact(value):
        return value.replace(password, "[redacted]")

    def inspect(container):
        owner = json.loads(command(["docker", "inspect", container]))[0]
        if owner["Id"] != container or owner["Config"]["Labels"].get(LABEL) != nonce:
            raise RuntimeError("owned container identity changed")
        return owner

    print(directory, flush=True)
    try:
        network = command(["docker", "network", "create", "--label", LABEL + "=" + nonce, "nyadb-manticore-lifecycle-" + nonce])
        for role in ["coordinator", "remote"]:
            # Pin the published port across stop/start; Docker's dynamic host
            # ports can change on restart. A collision fails fixture creation.
            with socket.socket() as reservation:
                reservation.bind(("127.0.0.1", 0))
                port = reservation.getsockname()[1]
            config = directory / (role + ".conf")
            config.write_text("searchd {\nlisten = 0.0.0.0:9306:mysql\nlisten = 0.0.0.0:9308:http\nlisten = 0.0.0.0:9312\nlog = /var/log/manticore/searchd.log\npid_file = /var/run/manticore/searchd.pid\ndata_dir = /var/lib/manticore\n" + ("auth = 1\n" if args.auth else "") + ("" if args.buddy else "buddy_path =\n") + "}\n")
            container = command(["docker", "run", "-d", "--name", "nyadb-manticore-" + role + "-" + nonce,
                                 "--label", LABEL + "=" + nonce, "--network", network, "--memory=512m", "--cpus=1",
                                 "-p", "127.0.0.1:" + str(port) + ":9306", "--mount", "type=bind,source=" + str(config) + ",target=/etc/manticoresearch/manticore.conf",
                                 image, "searchd", "-c", "/etc/manticoresearch/manticore.conf", "--nodetach"])
            containers.append(container)
            owner = inspect(container)
            (directory / (role + "-owner.json")).write_text(json.dumps(owner, indent=2))
            endpoints.append("127.0.0.1:" + str(port))
            wait_server(port)
            if args.auth:
                result = subprocess.run(["docker", "exec", "-i", "--user", "manticore", container, "searchd", "--config", "/etc/manticoresearch/manticore.conf", "--auth-non-interactive"], input="nyadb_admin\n" + password + "\n" + password + "\n", capture_output=True, text=True, timeout=30)
                (directory / (role + "-bootstrap.log")).write_text(redact(result.stdout + result.stderr))
                if result.returncode:
                    raise RuntimeError("owned authentication bootstrap failed")
        if args.auth:
            # Native agent delegation requires identical stored authentication
            # data, including its random salts; equal passwords alone do not
            # suffice. Keep these bytes in memory and the owned server volume.
            auth_data = subprocess.check_output(["docker", "exec", containers[0], "cat", "/var/lib/manticore/auth.json"])
            subprocess.run(["docker", "exec", "-i", "--user", "manticore", containers[1], "sh", "-c", "cat > /var/lib/manticore/auth.json"], input=auth_data, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, check=True)
            command(["docker", "restart", "--time", "3", containers[1]])
            wait_server(int(endpoints[1].rsplit(":", 1)[1]))
            if subprocess.check_output(["docker", "exec", containers[1], "cat", "/var/lib/manticore/auth.json"]) != auth_data:
                raise RuntimeError("owned native agent authentication data differs")
            del auth_data
            report["agent_authentication_synchronized"] = True
        agent = next(iter(inspect(containers[1])["NetworkSettings"]["Networks"].values()))["IPAddress"] + ":9312"
        env = {"GOWORK": "off", "NYADB_MANTICORE_PUBLIC_IT": "1", "NYADB_MANTICORE_LIFECYCLE_IT": "1",
               "NYADB_MANTICORE_ENDPOINT": endpoints[0], "NYADB_MANTICORE_REMOTE_ENDPOINT": endpoints[1],
               "NYADB_MANTICORE_AGENT_ADDRESS": agent, "NYADB_MANTICORE_VERSION": args.version, "NYADB_MANTICORE_EVIDENCE": str(directory)}
        report["environment"] = env
        secrets_env = {"NYADB_MANTICORE_USERNAME": "nyadb_admin", "NYADB_MANTICORE_PASSWORD": password} if args.auth else {}
        test_command = ["go", "test", "-p=1", "-race", "-count=1", "-v", "-timeout=300s", "-run", "^TestManticoreNativePublicRemote"] + args.packages
        report["command"] = test_command
        started = time.monotonic()
        with (directory / "test.log").open("w") as log:
            client = subprocess.Popen(test_command, cwd=source, env={**os.environ, **env, **secrets_env}, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
            deadline, handled = time.monotonic() + 900, set()
            while client.poll() is None:
                if time.monotonic() > deadline:
                    raise RuntimeError("native lifecycle test timeout")
                for request in (directory / "lifecycle").glob("request-*.json"):
                    if request.name in handled:
                        continue
                    task = json.loads(request.read_text())
                    identifier, action = task["id"], task["action"]
                    if request.name != "request-" + identifier + ".json" or len(identifier) != 32 or any(c not in "0123456789abcdef" for c in identifier) or action not in ["stop", "start"]:
                        raise RuntimeError("invalid native lifecycle request")
                    container = containers[1]
                    inspect(container)
                    if action == "stop":
                        command(["docker", "stop", "--time", "3", container])
                    else:
                        command(["docker", "start", container])
                        owner = inspect(container)
                        if next(iter(owner["NetworkSettings"]["Networks"].values()))["IPAddress"] + ":9312" != agent or "127.0.0.1:" + owner["NetworkSettings"]["Ports"]["9306/tcp"][0]["HostPort"] != endpoints[1]:
                            raise RuntimeError("original remote endpoint changed")
                        wait_server(int(endpoints[1].rsplit(":", 1)[1]))
                    (directory / "lifecycle" / ("observed-" + identifier + ".json")).write_text(json.dumps({"action": action, "container": container, "owner": inspect(container)}, indent=2))
                    ack = directory / "lifecycle" / ("ack-" + identifier + ".json")
                    tmp = ack.with_suffix(".tmp")
                    tmp.write_text(json.dumps({"Endpoint": endpoints[1]}))
                    tmp.replace(ack)
                    handled.add(request.name)
                time.sleep(.03)
        report.update(exit_code=client.returncode, seconds=time.monotonic()-started,
                      status="passed" if client.returncode == 0 else "failed", lifecycle_actions=len(handled))
    except BaseException as exc:
        report.update(status="failed", error=redact(repr(exc)))
        (directory / "exception.log").write_text(redact(traceback.format_exc()))
    finally:
        if client is not None and client.poll() is None:
            os.killpg(client.pid, signal.SIGTERM)
            try:
                client.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(client.pid, signal.SIGKILL)
                client.wait()
        for index, container in enumerate(containers):
            inspect(container)
            (directory / (str(index) + "-server.log")).write_text(redact(command(["docker", "logs", container])))
            command(["docker", "rm", "-f", "-v", container])
        report["owned_containers_removed"] = True
        if network:
            owner = json.loads(command(["docker", "network", "inspect", network]))[0]
            if owner["Labels"].get(LABEL) != nonce:
                raise RuntimeError("owned network identity changed")
            command(["docker", "network", "rm", network])
        report["owned_network_removed"] = True
        log = directory / "test.log"
        if log.exists():
            log.write_text(redact(log.read_text()))
        after = snapshot(source)
        (directory / "source-after.json").write_text(json.dumps(after, indent=2))
        report["source_unchanged"] = before == after
        if before != after:
            report["status"] = "failed"
        (directory / "verification.json").write_text(json.dumps(report, indent=2))
        print(json.dumps(report), flush=True)
    return report["status"] == "passed"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument("--evidence", type=Path, default=Path("build/manticore/remote-lifecycle"))
    parser.add_argument("--version", choices=IMAGES, required=True)
    parser.add_argument("--auth", action="store_true")
    parser.add_argument("--buddy", action="store_true")
    parser.add_argument("--packages", nargs="+", default=["./internal/services/dbruntime", "./internal/ui/dataworkspace", "./internal/ui/shell"])
    args = parser.parse_args()
    if args.auth and args.version != "32.1.3":
        parser.error("native authentication fixture requires pinned32.1.3")
    raise SystemExit(0 if run(args) else 1)
