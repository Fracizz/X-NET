"""Opt-in Linux E2E test. Run python3 tests/netns.py ./dist/x-net as root.

The Hub runs in a fresh network namespace. Two additional namespaces have
routes only to that Hub; the office has a second veth to a fourth isolated
namespace simulating a LAN host. No named namespaces or host routes are used.
Requires iproute2, ping, unshare, nsenter, /dev/net/tun and agent-cli-x.
"""

import json
import os
import select
import signal
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path


SCRIPT = str(Path(__file__).resolve())
HUB = "198.18.0.1"
VIP = {"a": "10.93.1.9", "b": "10.93.1.10"}
LAN = "192.168.242.42"
PREFIX = LAN + "/32"
PORT = 37221


def echo(address):
    """Return the observed source IP with each datagram or stream."""
    with socket.socket() as tcp, socket.socket(type=socket.SOCK_DGRAM) as udp:
        tcp.bind((address, PORT))
        udp.bind((address, PORT))
        tcp.listen()
        print("ready", flush=True)
        while True:
            for channel in select.select([tcp, udp], [], [])[0]:
                if channel is udp:
                    data, src = udp.recvfrom(4096)
                    udp.sendto(src[0].encode() + data, src)
                else:
                    client, src = tcp.accept()
                    with client, client.makefile("rb") as stream:
                        client.settimeout(4)
                        client.sendall(src[0].encode() + stream.readline(65536))


def probe(address, source):
    with socket.create_connection((address, PORT), timeout=4) as tcp:
        data = os.urandom(4096).hex().encode() + b"\n"
        tcp.sendall(data)
        with tcp.makefile("rb") as stream:
            assert stream.readline() == source.encode() + data, "wrong TCP payload or source"
    with socket.socket(type=socket.SOCK_DGRAM) as udp:
        udp.settimeout(4)
        udp.connect((address, PORT))
        for _ in range(2):
            data = os.urandom(1024)
            udp.send(data)
            assert udp.recv(4096) == source.encode() + data, "wrong UDP payload or source"


def stop(proc):
    # The ai wrapper launches its own child in the same private process group.
    if proc.poll() is not None:
        return
    for sig in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(proc.pid, sig)
        except ProcessLookupError:
            pass
        try:
            proc.wait(timeout=4)
            return
        except subprocess.TimeoutExpired:
            pass
    raise TimeoutError("test service did not stop")


def run(binary, base, cleanup):
    nodes = {"hub": []}

    def env(node):
        return {
            "PATH": os.environ["PATH"], "HOME": str(base), "LANG": "C.UTF-8",
            "XNET_HOME": str(base / node),
            "AGENT_CLI_X_HOME": str(base / (node + "-agent")),
            "AGENT_CLI_X_NO_UPDATE_CHECK": "1", "AGENT_CLI_X_FIREWALL": "off"
        }

    def cmd(node, *args, data=""):
        result = subprocess.run([*nodes[node], *args], input=data, env=env(node),
                                capture_output=True, text=True, timeout=20)
        if result.returncode:
            raise RuntimeError(f"{node}: {args[:3]} failed: {result.stderr[:500]}")
        return result.stdout.strip()

    def service(node, *args, ready=False):
        proc = subprocess.Popen([*nodes[node], *args], env=env(node), start_new_session=True,
                                stdin=subprocess.DEVNULL, text=True,
                                stdout=subprocess.PIPE if ready else subprocess.DEVNULL,
                                stderr=subprocess.DEVNULL if args[1:2] == ("ai",) else None)
        cleanup.callback(stop, proc)
        if ready:
            if not select.select([proc.stdout], [], [], 5)[0] or proc.stdout.readline().strip() != "ready":
                raise RuntimeError(f"{node}: test process failed to start")
            proc.stdout.close()
        return proc

    def started(proc, predicate):
        deadline = time.monotonic() + 5
        while not predicate():
            if proc.poll() is not None or time.monotonic() >= deadline:
                raise RuntimeError(f"service {proc.pid} did not become ready")
            time.sleep(.05)

    def cli(node, *args, data=""):
        return cmd(node, binary, *args, data=data)

    def wait(node, predicate):
        timeout = time.monotonic() + 18
        while True:
            state = json.loads(cli(node, "status"))
            if predicate(state):
                return state
            if time.monotonic() >= timeout:
                raise TimeoutError(f"{node}: {state}")
            time.sleep(.1)

    def ready(node, extra=lambda s: True):
        return wait(node, lambda s: s["Phase"] == "online" and s["VirtualReady"] and s["PeerReady"] and extra(s))

    def ping_both():
        for node, other in (("a", "b"), ("b", "a")):
            cmd(node, "ping", "-n", "-c", "2", "-i", "0.2", "-W", "2", VIP[other])

    def routes(node):
        return cmd(node, "ip", "-4", "route", "show", "table", "all")

    def pair(left, right, subnet, right_host=2):
        # Both ends are created inside the already isolated Hub namespace.
        a, b = f"{left}-{right}", f"{right}-{left}"
        cmd("hub", "ip", "link", "add", "name", a, "type", "veth", "peer", "name", b)
        for node, interface, host in ((left, a, 1), (right, b, right_host)):
            if node != "hub":
                cmd("hub", "ip", "link", "set", interface, "netns", pids[node])
            cmd(node, "ip", "address", "add", f"{subnet}.{host}/24", "dev", interface)
            cmd(node, "ip", "link", "set", interface, "up")

    # Fail closed before the first network mutation, including on direct invocation.
    if os.path.samefile("/proc/self/ns/net", f"/proc/{os.getppid()}/ns/net"):
        raise RuntimeError("missing outer namespace")
    links = json.loads(cmd("hub", "ip", "-j", "link", "show"))
    if len(links) != 1 or links[0]["ifname"] != "lo" or "UP" in links[0]["flags"]:
        raise RuntimeError("expected an empty outer namespace")
    cmd("hub", "ip", "link", "set", "lo", "up")
    cmd("hub", "ip", "address", "add", HUB + "/32", "dev", "lo")
    pids = {}
    for node in ("a", "b", "lan"):
        keeper = service("hub", "unshare", "-n", "--", sys.executable, "-c",
                         'import time; print("ready", flush=True); time.sleep(300)', ready=True)
        pids[node] = str(keeper.pid)
        nodes[node] = ["nsenter", "-n", "-t", pids[node], "--"]
        cmd(node, "ip", "link", "set", "lo", "up")
    for node, subnet in (("a", "198.18.1"), ("b", "198.18.2")):
        pair("hub", node, subnet)
        cmd(node, "ip", "route", "add", HUB + "/32", "via", subnet + ".1")
    pair("b", "lan", "192.168.242", 42)
    cmd("a", "ip", "address", "add", "192.168.23.1/24", "dev", "a-hub")
    baseline = {node: routes(node) for node in VIP}
    for node in VIP:
        cmd(node, "ping", "-n", "-c", "1", "-W", "1", HUB)
    service("lan", sys.executable, SCRIPT, "--echo", LAN, ready=True)
    cmd("b", sys.executable, SCRIPT, "--probe", LAN, "192.168.242.1")

    addr = HUB + ":16004"
    args = ["hub", "-listen", addr, "-host", addr, "-overlay", "10.93.1.8/30",
            "-data", str(base / "hub.json")]
    if os.environ.get("XNET_GROUP_TEST") == "1":
        # Normally force the integrated relay to test it independently of ICE.
        relay_only = os.environ.get("XNET_GROUP_DIRECT") != "1"
        pair("hub", "lan", "198.18.3")
        cmd("lan", "ip", "route", "add", HUB + "/32", "via", "198.18.3.1")
        code = cli("hub", *args, "-group-code")
        assert code.startswith("xnh1.")
        hub = service("hub", binary, *args)
        started(hub, lambda: addr in cmd("hub", "ss", "-H", "-lnt"))
        def launch(node):
            proc = service(node, "env", "XNET_RELAY_ONLY=" + str(int(relay_only)), binary, "daemon")
            started(proc, lambda: (base / node / ".ipc" / "ctl").is_socket())
            return proc
        def group_ready(node, count=2):
            return wait(node, lambda s: s["Mesh"]["VirtualReady"]
                        and len(s["Mesh"]["Peers"] or []) == count
                        and all(p["Online"] and (not relay_only or p["Path"] == "relay") for p in s["Mesh"]["Peers"]))["Mesh"]
        def native(mode, data=""):
            subprocess.run([*nodes["b"], os.environ["XNET_TEST_PIPE"], "-test.run=^TestLiveNative$"],
                           env={**env("b"), "XNET_NATIVE_SHOTS": os.getenv("XNET_SCREENSHOTS", ""),
                                "XNET_NATIVE_MODE": mode}, input=data, text=True, check=True, timeout=30)
        devices = ("a", "b", "lan")
        clients, addresses = {}, {}
        for node in devices:
            clients[node] = launch(node)
            if node == "b" and os.getenv("XNET_TEST_PIPE"):
                native("group", code)
                result = cli(node, "mesh", "status")
            else:
                result = cli(node, "mesh", "join", "-", data=code)
            assert code not in result and "xnr1." not in result
            view = json.loads(result)
            assert view["Managed"] and view["Running"] and view["AutoStart"]
            assert view["Name"] == socket.gethostname()
            addresses[node] = view["Address"]
        assert len(set(addresses.values())) == 3
        for node in devices:
            group_ready(node)
        for node in devices:
            for other in devices:
                if other != node:
                    cli(node, "ping", addresses[other])
        print("PASS: one shared code, three clients, six live paths", flush=True)
        if os.getenv("XNET_TEST_PIPE"):
            native("rename")
        else:
            cli("b", "mesh", "rename", "办公室")
        for node in ("a", "lan"):
            wait(node, lambda s: any(p["Address"] == addresses["b"] and p["Name"] == "办公室"
                                     for p in s["Mesh"]["Peers"]))
        stop(clients["b"])
        stop(hub)
        hub = service("hub", binary, *args)
        started(hub, lambda: addr in cmd("hub", "ss", "-H", "-lnt"))
        launch("b")
        view = group_ready("b")
        assert view["Name"] == "办公室" and view["Address"] == addresses["b"]
        cli("a", "mesh", "share", addresses["b"], "192.168.23.0/24")
        wait("b", lambda s: any(p["Offered"] == ["192.168.23.0/24"] for p in s["Mesh"]["Peers"]))
        assert all(not p["Offered"] for p in group_ready("lan")["Peers"])
        cli("b", "mesh", "leave")
        for node in ("a", "lan"):
            assert not group_ready(node, 1)["Peers"][0]["Shared"]
        cli("b", "mesh", "join", "-", data=code)
        assert all(not p["Shared"] for p in group_ready("a")["Peers"])
        print("PASS: rename, client and Hub restart, targeted grants, leave and rejoin", flush=True)
        return

    codes = [line.split()[1] for line in cli("hub", *args, "-codes").splitlines()]
    hub = service("hub", binary, *args)
    started(hub, lambda: addr in cmd("hub", "ss", "-H", "-lnt"))
    for node in VIP:
        daemon = service(node, binary, "daemon")
        started(daemon, lambda: (base / node / ".ipc" / "ctl").is_socket())
    cli("b", "join", "office", "-", data=codes[1])
    wait("b", lambda s: s["Phase"] == "waiting")
    cli("a", "join", "home", "-", data=codes[0])
    for node in VIP:
        state = ready(node)
        assert state["Address"] == VIP[node] and not state["Shared"] and not state["Active"]
        service(node, sys.executable, SCRIPT, "--echo", VIP[node], ready=True)
    ping_both()
    (office,) = json.loads(cli("a", "peers"))
    assert office["Name"] == "office" and office["Address"] == VIP["b"]
    assert office["VirtualReady"] and office["Phase"] == "online"
    for node, ping_args, dest in [("a", ["office"], "b"), ("b", [], "a")]:
        reply = json.loads(cli(node, "ping", *ping_args))
        assert reply["Reachable"] and reply["Address"] == VIP[dest]
    for node, other in (("a", "b"), ("b", "a")):
        cmd(node, sys.executable, SCRIPT, "--probe", VIP[other], VIP[node])
    print("PASS: isolated Hub and clients, custom overlay, peers, bidirectional CLI/system ping, TCP and UDP", flush=True)

    # Only the assigned virtual IP is bound. No existing Agent CLI X configuration is used.
    workspace = base / "work"
    workspace.mkdir()
    address = VIP["b"] + ":47821"
    cli("b", "ai", "init", "--listen", address, "--workspace", "work=" + str(workspace))
    config = (base / "b-agent/config.toml").read_text()
    token = next(line.split('"')[1] for line in config.splitlines() if line.startswith("token"))
    fp = cli("b", "ai", "fingerprint")
    agent = service("b", binary, "ai", "serve", "--foreground")
    started(agent, lambda: address in cmd("b", "ss", "-H", "-lnt"))
    cli("a", "ai", "pair", "office", fp, data=token)
    assert cmd("b", "hostname") in cli("a", "ai", "exec", "office", "hostname")
    payload = os.urandom(32768)
    (base / "input.bin").write_bytes(payload)
    cli("a", "ai", "put", "office", str(base / "input.bin"), "work:file.bin")
    assert (workspace / "file.bin").read_bytes() == payload
    cli("a", "ai", "get", "office", "work:file.bin", str(base / "output.bin"))
    assert (base / "output.bin").read_bytes() == payload
    cli("b", "ai", "stop")
    agent.wait(timeout=6)
    print("PASS: Agent CLI X over overlay, hostname and 32 KiB put/get", flush=True)

    cli("b", "share", PREFIX)
    ready("a", lambda s: s["Offered"] == [PREFIX])
    assert LAN not in routes("a")
    cli("a", "accept", PREFIX)
    ready("a", lambda s: s["Active"] == [PREFIX])
    ready("b")
    assert LAN in routes("a")
    cmd("a", sys.executable, SCRIPT, "--probe", LAN, "192.168.242.1")
    if os.getenv("XNET_SCREENSHOTS") and os.getenv("XNET_TEST_PIPE"):
        subprocess.run([*nodes["a"], os.environ["XNET_TEST_PIPE"], "-test.run=^TestLiveNative$"],
                       env={**env("a"), "XNET_NATIVE_SHOTS":os.environ["XNET_SCREENSHOTS"], "XNET_NATIVE_MODE":"live"},
                       check=True, input=cli("hub",*args,"-admin-code"), text=True, timeout=45)
        wait("b", lambda s: s["Phase"] == "denied")
        wait("a", lambda s: s["Phase"] == "waiting" and not s["Active"])
        assert LAN not in routes("a") and routes("b") == baseline["b"]
        new = [line.split()[1] for line in cli("hub", *args, "-codes").splitlines()]
        assert new[0] == codes[0] and new[1] != codes[1]
        cli("b", "join", "office", "-", data=new[1])
        ready("a")
        ready("b")
        ping_both()
        cli("b", "share", PREFIX)
        ready("a", lambda s: s["Active"] == [PREFIX])
        print("PASS: rotated B in UI, old code rejected, routes removed, new code restored connectivity", flush=True)
    cli("b", "unshare", PREFIX)
    ready("a", lambda s: not s["Active"] and not s["Offered"])
    ready("b")
    assert LAN not in routes("a")
    ping_both()
    print("PASS: remote LAN TCP/UDP, withdrawal, overlay remains reachable", flush=True)

    conflict = "192.168.23.0/24"
    cli("b", "share", conflict)
    ready("a",lambda s: s["Offered"]==[conflict])
    cli("a","accept",conflict)
    state = ready("a",lambda s: s["Problem"] and not s["Active"])
    assert "冲突" in state["Problem"]
    ready("b")
    ping_both()
    assert "dev a-hub" in cmd("a","ip","route","get","192.168.23.2")
    print("PASS: overlapping LAN refused, peer /32 still working", flush=True)
    cli("a", "disconnect")
    wait("b", lambda s: s["Phase"] == "waiting")
    cli("b", "disconnect")
    for node in VIP:
        assert routes(node) == baseline[node], f"{node} routes changed after disconnect"
    print("PASS: both clients restored original routes", flush=True)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions required; disable Python optimization")
    if sys.argv[1:2] == ["--echo"]:
        echo(sys.argv[2])
    elif sys.argv[1:2] == ["--probe"]:
        probe(*sys.argv[2:])
    elif sys.argv[1:2] == ["--inside"]:
        with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
            run(sys.argv[2], Path(tmp), stack)
    elif len(sys.argv) == 2:
        path = str(Path(sys.argv[1]).resolve(strict=True))
        sys.exit(subprocess.call(["unshare", "-n", "--", sys.executable, SCRIPT, "--inside", path]))
    else:
        sys.exit("usage: python3 tests/netns.py ./dist/x-net")
