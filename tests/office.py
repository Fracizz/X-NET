"""Home-to-office acceptance. The office PC sits on a 10.x network and can reach
192.168.252.0/24 through its own router. The home PC must reach it via the mesh.

Run python3 tests/office.py ./dist/x-net as root. By default a private relay is
started on loopback. Set XNET_RELAY_TEST_FILE to a 0600 file holding one relay
code to use a deployed relay instead. Every scenario runs concurrently in fresh
network namespaces, which reach the relay only through a Unix socket forwarder.
Host routes, firewall rules and interfaces are never modified. Pass scenario
names after the binary to select them.
"""
import base64
import json
import os
import re
import select
import socket
import subprocess
import sys
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from pathlib import Path

sys.dont_write_bytecode = True
from netns import SCRIPT as HELPER, stop

HOME, OFFICE = "10.89.0.1", "10.89.0.2"
SERVER, LAN = "192.168.252.17", "192.168.252.0/24"
SPLIT = ("0.0.0.0/1", "128.0.0.0/1")

# home address, extra home routes, office address, office routes to the server
SCENARIOS = {
    "plain": ("192.168.1.10/24", (), "10.1.2.25/24", (LAN,)),
    "office-default-route": ("192.168.1.10/24", (), "10.1.2.25/24", ("default",)),
    "office-10-8": ("192.168.1.10/24", (), "10.1.2.25/8", (LAN,)),
    "home-10-8": ("10.0.0.10/8", (), "10.1.2.25/24", (LAN,)),
    "same-10-24": ("10.1.2.25/24", (), "10.1.2.25/24", (LAN,)),
    "home-split-default": ("192.168.1.10/24", SPLIT, "10.1.2.25/24", (LAN,)),
    "office-split-default": ("192.168.1.10/24", (), "10.1.2.25/24", (*SPLIT, LAN)),
    "home-192-168-16": ("192.168.1.10/16", (), "10.1.2.25/24", (LAN,)),
}


def forward(listener, connect):
    """Copy each accepted stream to a new connection until either side closes."""
    def pump(src, dst):
        try:
            while data := src.recv(65536):
                dst.sendall(data)
        except OSError:
            pass
        for s in (src, dst):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    def handle(client):
        try:
            with client, connect() as remote:
                other = threading.Thread(target=pump, args=(remote, client), daemon=True)
                other.start()
                pump(client, remote)
                other.join()
        except OSError:
            pass

    while True:
        threading.Thread(target=handle, args=(listener.accept()[0],), daemon=True).start()


def unix(path):
    s = socket.socket(socket.AF_UNIX)
    s.connect(path)
    return s


def scenario(name, binary, base, code, relay, uplink):
    home_ip, home_routes, office_ip, office_routes = SCENARIOS[name]
    pids, started = {}, time.monotonic()
    base.mkdir()
    with ExitStack() as cleanup:
        def argv(node, *args):
            env = {"PATH": os.environ["PATH"], "LANG": "C.UTF-8", "HOME": str(base),
                   "XNET_HOME": str(base / node), "XNET_STUN": ""}
            return ["nsenter", "-n", "-t", pids[node], "--", *args], env

        def cmd(node, *args, data="", denied=False):
            command, env = argv(node, *args)
            r = subprocess.run(command, env=env, input=data, text=True, capture_output=True, timeout=25)
            if denied:
                assert r.returncode, f"{node}: expected refusal of {args[:3]}"
            elif r.returncode:
                detail = re.sub(r"xn[pr]1\.[\w-]+", "[hidden]", r.stderr)
                raise RuntimeError(f"{node}: {args[1:4]} failed: {detail[-400:]}")
            return r.stdout.strip()

        def spawn(command, env=None):
            p = subprocess.Popen(command, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                 text=True, start_new_session=True)
            cleanup.callback(p.stdout.close)
            cleanup.callback(stop, p)
            return p

        def ready(p):
            assert select.select([p.stdout], [], [], 8)[0] and p.stdout.readline().strip() == "ready"

        def wait(label, check, timeout=30):
            begin = time.monotonic()
            while not check():
                if time.monotonic() - begin > timeout:
                    detail = {n: mesh(n, "status") for n in ("home", "office")}
                    for s in detail.values():
                        s.pop("Card", None)
                    raise TimeoutError(f"{label}: {json.dumps(detail, ensure_ascii=False)[:900]}")
                time.sleep(.2)
            return time.monotonic() - begin

        def mesh(node, *args, **kw):
            return json.loads(cmd(node, binary, "mesh", *args, **kw) or "null")

        def peer(node):
            return (mesh(node, "status")["Peers"] or [{}])[0]

        for node in ("home", "office", "router", "server"):
            p = spawn(["unshare", "-n", "--", sys.executable, "-c",
                       'import time; print("ready", flush=True); time.sleep(600)'])
            ready(p)
            pids[node] = str(p.pid)
            assert not os.path.samefile(f"/proc/{p.pid}/ns/net", "/proc/self/ns/net")
            cmd(node, "ip", "link", "set", "lo", "up")

        def link(a, b, dev, a_ip, b_ip):
            cmd(a, "ip", "link", "add", dev, "type", "veth", "peer", "name", "up0", "netns", pids[b])
            for node, nic, addr in ((a, dev, a_ip), (b, "up0", b_ip)):
                cmd(node, "ip", "address", "add", addr, "dev", nic)
                cmd(node, "ip", "link", "set", nic, "up")

        # The home LAN is a stub. Its gateway address exists only as a next hop.
        cmd("home", "ip", "link", "add", "up0", "type", "dummy")
        cmd("home", "ip", "address", "add", home_ip, "dev", "up0")
        cmd("home", "ip", "link", "set", "up0", "up")
        for route in home_routes:
            cmd("home", "ip", "route", "add", route, "dev", "up0")
        link("router", "office", "office0", "10.1.2.1/" + office_ip.split("/")[1], office_ip)
        link("router", "server", "lan0", "192.168.252.1/24", SERVER + "/24")
        cmd("router", "sysctl", "-qw", "net.ipv4.ip_forward=1")
        cmd("server", "ip", "route", "add", "default", "via", "192.168.252.1")
        for route in office_routes:
            cmd("office", "ip", "route", "add", route, "via", "10.1.2.1")
        ready(spawn(*argv("server", sys.executable, HELPER, "--echo", SERVER)))
        source = office_ip.split("/")[0]
        cmd("office", sys.executable, HELPER, "--probe", SERVER, source)
        cmd("home", sys.executable, HELPER, "--probe", SERVER, HOME, denied=True)

        cards = {}
        for node, vip in (("home", HOME), ("office", OFFICE)):
            cmd(node, "ip", "address", "add", relay[0] + "/32", "dev", "lo")
            ready(spawn(*argv(node, sys.executable, __file__, "--forward", *relay, uplink)))
            spawn(*argv(node, binary, "daemon"))
            begin = time.monotonic()
            while not (base / node / ".ipc/ctl").is_socket():
                assert time.monotonic() - begin < 8, "daemon failed to start"
                time.sleep(.05)
            mesh(node, "init", node, vip)
            mesh(node, "relay", "add", "-", data=code)
            cards[node] = mesh(node, "card")["Card"]
        mesh("home", "add", "-", data=cards["office"])
        mesh("office", "add", "-", data=cards["home"])
        for node in ("home", "office"):
            mesh(node, "up")
        online = wait("peers online", lambda: peer("home").get("Online") and peer("office").get("Online"))
        cmd("home", "ping", "-n", "-c", "1", "-W", "4", OFFICE)
        mesh("office", "share", HOME, LAN)
        wait("offer", lambda: LAN in (peer("home").get("Offered") or []))
        mesh("home", "accept", OFFICE, LAN)
        active = wait("route active", lambda: LAN in (peer("home").get("Active") or []))
        assert "dev X-Net" in cmd("home", "ip", "route", "get", SERVER)
        cmd("home", "ping", "-n", "-c", "1", "-W", "4", SERVER)
        cmd("home", sys.executable, HELPER, "--probe", SERVER, source)
        # Traffic outside the grant keeps using the original network.
        for other in ("192.168.251.9", "10.3.4.5"):
            r = subprocess.run(argv("home", "ip", "route", "get", other)[0], capture_output=True, text=True)
            assert "X-Net" not in r.stdout, other
        return f"online {online:.1f}s, route {active:.1f}s, total {time.monotonic() - started:.0f}s"


def main():
    binary = str(Path(sys.argv[1]).resolve(strict=True))
    names = sys.argv[2:] or list(SCENARIOS)
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        base = Path(tmp)
        path = os.getenv("XNET_RELAY_TEST_FILE")
        if path:
            info = Path(path)
            assert info.is_file() and not info.is_symlink() and not info.stat().st_mode & 0o077, "use a private file"
            code = info.read_text().strip()
            raw = code.split(".", 1)[1]
            host = json.loads(base64.urlsafe_b64decode(raw + "=" * (-len(raw) % 4)))["Host"]
            relay = tuple(host.rsplit(":", 1))
            target = (relay[0], int(relay[1]))
        else:
            with socket.create_server(("127.0.0.1", 0)) as s:
                target = s.getsockname()
            relay = ("198.18.0.1", "16006")
            args = [binary, "relay", "-host", ":".join(relay), "-listen", "%s:%d" % target,
                    "-data", str(base / "relay.json")]
            code = subprocess.run([*args, "-code"], check=True, capture_output=True, text=True).stdout.strip()
            stack.callback(stop, subprocess.Popen(args, start_new_session=True, stderr=subprocess.DEVNULL))
        uplink = str(base / "uplink")
        listener = socket.socket(socket.AF_UNIX)
        listener.bind(uplink)
        listener.listen(64)
        threading.Thread(target=forward, args=(listener, lambda: socket.create_connection(target, 8)),
                         daemon=True).start()

        def attempt(name):
            try:
                return name, True, scenario(name, binary, base / name, code, relay, uplink)
            except Exception as e:  # Report every scenario, not only the first failure.
                return name, False, f"{type(e).__name__}: {e}"

        with ThreadPoolExecutor(max_workers=len(names)) as pool:
            results = list(pool.map(attempt, names))
    for name, ok, detail in results:
        print("PASS" if ok else "FAIL", name, "·", detail, flush=True)
    return not all(ok for _, ok, _ in results)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--forward"]:
        server = socket.create_server((sys.argv[2], int(sys.argv[3])))
        print("ready", flush=True)
        forward(server, lambda: unix(sys.argv[4]))
    sys.exit(main())
