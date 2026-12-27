"""Isolated Linux mesh integration. Run python3 tests/mesh.py ./dist/x-net.

With XNET_TEST_RELAY=1 the A-C link is physically absent. The independent
relay is stopped and restarted during active sessions. B has no relay.
Set XNET_TEST_AI=1 to exercise Agent CLI X with fresh temporary workspaces.
Only fresh network namespaces are used. Requires iproute2, ping, unshare,
nsenter, sysctl and /dev/net/tun. No external service or existing ID is used.
"""

import json
import os
import re
import select
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from itertools import permutations
from pathlib import Path

sys.dont_write_bytecode = True
from netns import SCRIPT as HELPER, stop

VIP = {"a": "10.89.0.1", "b": "10.89.0.2", "c": "10.89.0.3"}
SERVER = "192.168.252.17"
GRANT = SERVER + "/32"
NAS = "192.168.23.42"
NAS_GRANT = NAS + "/32"
RELAY = "198.18.0.1"


def run(binary, base, cleanup):
    relay_mode = os.getenv("XNET_TEST_RELAY") == "1"
    nodes = {"lab": []}
    pids, daemons, cards = {}, {}, {}

    def command(node, *args):
        return [*nodes[node], *args], {
            "PATH": os.environ["PATH"], "LANG": "C.UTF-8",
            "HOME": str(base), "XNET_HOME": str(base / node), "XNET_STUN": "",
            "AGENT_CLI_X_HOME": str(base / (node + "-agent")),
            "AGENT_CLI_X_NO_UPDATE_CHECK": "1", "AGENT_CLI_X_FIREWALL": "off",
            "GORACE": "atexit_sleep_ms=0 halt_on_error=1",
        }

    def cmd(node, *args, data="", denied=False):
        argv, env = command(node, *args)
        result = subprocess.run(argv, env=env, input=data, text=True,
                                capture_output=True, timeout=15)
        if denied:
            assert result.returncode > 0, f"{node}: expected refusal of {args[:3]}"
        elif result.returncode:
            detail = re.sub(r"xn[pr]1\.[\w-]+", "[hidden]", result.stderr)
            raise RuntimeError(f"{node}: {args[:3]} failed: {detail[:300]}")
        return result.stdout.strip()

    def service(node, *args, ready=False):
        argv, env = command(node, *args)
        proc = subprocess.Popen(argv, stdin=subprocess.DEVNULL, env=env,
                                stdout=subprocess.PIPE if ready else subprocess.DEVNULL,
                                text=True, start_new_session=True)
        if ready:
            cleanup.callback(proc.stdout.close)
        cleanup.callback(stop, proc)
        if ready:
            if not select.select([proc.stdout], [], [], 5)[0] or proc.stdout.readline().strip() != "ready":
                raise RuntimeError(f"{node}: service failed to start")
        return proc

    def wait(label, check, proc=None, timeout=25):
        deadline = time.monotonic() + timeout
        while not check():
            if time.monotonic() >= deadline or (proc and proc.poll() is not None):
                raise TimeoutError(label)
            time.sleep(.15)

    def ip(node, *args):
        return cmd(node, "ip", *args)

    def routes(node):
        return sorted(ip(node, "-4", "route", "show", "table", "all").splitlines())

    def pair(left, right, left_ip, right_ip):
        a, b = f"{left}-{right}", f"{right}-{left}"
        ip("lab", "link", "add", a, "type", "veth", "peer", "name", b)
        for node, dev, addr in ((left, a, left_ip), (right, b, right_ip)):
            if node != "lab":
                ip("lab", "link", "set", dev, "netns", pids[node])
            ip(node, "address", "add", addr + "/24", "dev", dev)
            ip(node, "link", "set", dev, "up")

    def mesh(node, *args, **kwargs):
        return cmd(node, binary, "mesh", *args, **kwargs)

    def status(node):
        return json.loads(mesh(node, "status"))

    def peers(node):
        state = status(node)
        assert state["Address"] == VIP[node]
        return {p["Address"]: p for p in (state["Peers"] or [])}

    def ready(node, other, path=None, check=lambda p: True):
        if path is None:
            path = "relay" if relay_mode and {node, other} == {"a", "c"} else "direct"

        def match():
            s = status(node)
            p = next((p for p in s["Peers"] or [] if p["Address"] == VIP[other]), None)
            return (s["Running"] and s["VirtualReady"] and p and p["Path"] == path
                    and p["Online"] == (path != "offline") and check(p))

        try:
            wait(f"{node} -> {other}: expected {path}", match)
        except TimeoutError:
            for client in (node, other):
                s = status(client)
                print(client, "Running", s["Running"], "VirtualReady", s["VirtualReady"],
                      [{k: p.get(k) for k in ("Address", "Online", "Path", "Offered", "Shared",
                                               "Accepted", "Active")} for p in s["Peers"] or []])
            raise

    def relay():
        proc = service("lab", binary, *relay_args)
        wait("relay listener", lambda: ":16006" in cmd("lab", "ss", "-H", "-lnt"), proc)
        return proc

    def daemon(node):
        proc = service(node, binary, "daemon")
        daemons[node] = proc
        wait(f"{node} local IPC", lambda: (base / node / ".ipc" / "ctl").is_socket(), proc)

    def exchange(node, target, source=None):
        # Each responder returns the observed source IP as well as random
        # application data over TCP and UDP. Verify both, including on LANs.
        dst = VIP.get(target, target)
        assert "dev X-Net" in ip(node, "route", "get", dst)
        cmd(node, "ping", "-n", "-c", "1", "-W", "2", dst)
        cmd(node, sys.executable, HELPER, "--probe", dst, source or VIP[node])

    def unavailable(node, dst):
        cmd(node, "ip", "route", "get", dst, denied=True)

    def all_online():
        for node, other in permutations(VIP, 2):
            ready(node, other)

    def counters():
        paths = ["a-b", "b-c", "a-lab" if relay_mode else "a-c"]
        totals = {}
        for link in paths:
            node = link[0]
            stats = json.loads(ip(node, "-s", "-j", "link", "show", "dev", link))[0]["stats64"]
            for direction in ("tx", "rx"):
                totals[link, direction] = stats[direction]["bytes"]
        return totals

    # No mutation before proving this is an empty, isolated network namespace.
    if os.path.samefile("/proc/self/ns/net", f"/proc/{os.getppid()}/ns/net"):
        raise RuntimeError("missing outer namespace")
    links = json.loads(ip("lab", "-j", "link", "show"))
    if len(links) != 1 or links[0]["ifname"] != "lo" or "UP" in links[0]["flags"]:
        raise RuntimeError("expected an empty outer namespace")
    ip("lab", "link", "set", "lo", "up")
    for node in (*VIP, "router", "server", "nas"):
        proc = service("lab", "unshare", "-n", "--", sys.executable, "-c",
                       'import time; print("ready", flush=True); time.sleep(600)', ready=True)
        pids[node] = str(proc.pid)
        nodes[node] = ["nsenter", "-n", "-t", pids[node], "--"]
        ip(node, "link", "set", "lo", "up")

    # No bridges, default routes or shared underlay on the three clients.
    pair("c", "nas", "192.168.23.1", NAS)
    pair("a", "b", "172.20.1.1", "172.20.1.2")
    pair("b", "c", "172.20.2.2", "172.20.2.3")
    if relay_mode:
        # A and C can reach the relay but cannot reach any peer endpoint.
        ip("lab", "address", "add", RELAY + "/32", "dev", "lo")
        for node, subnet in (("a", "198.18.1"), ("c", "198.18.2")):
            pair("lab", node, subnet + ".1", subnet + ".2")
            ip(node, "route", "add", RELAY + "/32", "via", subnet + ".1")
        for node, other in (("a", "c"), ("c", "a")):
            for nic in json.loads(ip(other, "-j", "-4", "addr", "show", "scope", "global")):
                for info in nic.get("addr_info", []):
                    unavailable(node, info["local"])
        relay_args = ["relay", "-host", RELAY + ":16006", "-listen", ":16006",
                      "-data", str(base / "relay.json")]
        raw = cmd("lab", binary, *relay_args, "-code")
        codes = re.findall(r"xnr1\.[A-Za-z0-9_-]+", raw)
        assert len(codes) == 1, "expected one relay invitation"
        relay_proc = relay()
    else:
        pair("a", "c", "172.20.3.1", "172.20.3.3")

    pair("b", "router", "192.168.10.25", "192.168.10.1")
    pair("router", "server", "192.168.252.1", SERVER)
    cmd("router", "sysctl", "-qw", "net.ipv4.ip_forward=1")
    ip("b", "route", "add", "192.168.252.0/24", "via", "192.168.10.1")
    ip("server", "route", "add", "default", "via", "192.168.252.1")
    service("server", sys.executable, HELPER, "--echo", SERVER, ready=True)
    cmd("b", sys.executable, HELPER, "--probe", SERVER, "192.168.10.25")
    service("nas", sys.executable, HELPER, "--echo", NAS, ready=True)
    cmd("c", sys.executable, HELPER, "--probe", NAS, "192.168.23.1")
    baseline = {n: routes(n) for n in VIP}
    unavailable("a", SERVER)
    unavailable("c", SERVER)
    unavailable("a", NAS)
    unavailable("b", NAS)

    for node in VIP:
        daemon(node)
        # The card, not an implicit well-known port, must drive discovery.
        port = ["16008"] if node == "b" else []
        mesh(node, "init", {"a":"家里电脑", "b":"公司电脑", "c":"NAS 网关"}[node], VIP[node], *port)
        cards[node] = json.loads(mesh(node, "card"))["Card"]
        assert cards[node].startswith("xnp1.")
        if relay_mode and node in ("a", "c"):
            mesh(node, "relay", "add", "-", data=codes[0] + "\n")
    mesh("a", "add", "-", data=cards["a"] + "\n", denied=True)
    for node, other in permutations(VIP, 2):
        mesh(node, "add", "-", data=cards[other] + "\n")
    for node in VIP:
        assert set(peers(node)) == set(VIP.values()) - {VIP[node]}
        mesh(node, "up")
    all_online()
    for node in VIP:
        service(node, sys.executable, HELPER, "--echo", VIP[node], ready=True)
    before = counters()
    with ThreadPoolExecutor(max_workers=6) as pool:
        jobs = [pool.submit(exchange, n, p) for n, p in permutations(VIP, 2)]
        for job in jobs:
            job.result()
    # Each direction on each physical edge carries at least two 8193-byte
    # streams: one request plus the response to the opposite request.
    for edge, value in counters().items():
        assert value - before[edge] >= 2 * 8193, f"insufficient traffic on {edge}"
    mode = "A-C relay only, A-B and B-C direct" if relay_mode else "no Hub or relay"
    print(f"PASS: {mode}, six concurrent ICMP/TCP/UDP directions with verified sources", flush=True)

    # Simulate an OS that ignores echo in C's isolated network namespace.
    target = VIP["c"]
    fingerprint = peers("a")[target]["Fingerprint"]
    cmd("a", binary, "check", target, "stale", denied=True)
    cmd("a", binary, "check", SERVER, denied=True)
    cmd("c", "sysctl", "-qw", "net.ipv4.icmp_echo_ignore_all=1")
    try:
        result = json.loads(cmd("a", binary, "check", target, fingerprint))
        assert result["TunnelMS"] > 0 and not result["PingOK"] and not result.get("PingError"), result
        cmd("a", binary, "ping", target, denied=True)
        cmd("a", sys.executable, HELPER, "--probe", target, VIP["a"])
    finally:
        cmd("c", "sysctl", "-qw", "net.ipv4.icmp_echo_ignore_all=0")
    result = json.loads(cmd("a", binary, "check", target))
    assert result["TunnelMS"] > 0 and result["PingOK"], result
    print("PASS: fresh tunnel reply and TCP/UDP with ICMP ignored, then both checks pass", flush=True)

    if os.getenv("XNET_TEST_AI") == "1":
        def ai(node, *args, **opts):
            return cmd(node, binary, "ai", *args, **opts)

        for target in ("b", "c"):
            workspace = base / ("work-" + target)
            workspace.mkdir()
            address = VIP[target] + ":47821"
            ai(target, "init", "--listen", address, "--workspace", "work=" + str(workspace))
            config = (base / (target + "-agent/config.toml")).read_text()
            token = next(line.split('"')[1] for line in config.splitlines() if line.startswith("token"))
            fp = ai(target, "fingerprint")
            agent = service(target, binary, "ai", "serve", "--foreground")
            wait("agent listener", lambda: address in cmd(target, "ss", "-H", "-lnt"), agent)
            ai("a", "pair-mesh", "10.89.0.250", "unknown", fp, data=token, denied=True)
            alias = "test-" + target
            ai("a", "pair-mesh", VIP[target], alias, fp, data=token)
            assert cmd(target, "hostname") in ai("a", "exec", alias, "hostname")
            payload = os.urandom(32768)
            (base / "input.bin").write_bytes(payload)
            ai("a", "put", alias, str(base / "input.bin"), "work:file.bin")
            assert (workspace / "file.bin").read_bytes() == payload
            output = base / ("output-" + target)
            ai("a", "get", alias, "work:file.bin", str(output))
            assert output.read_bytes() == payload
            ai(target, "stop")
            agent.wait(timeout=6)
        print("PASS: two distinct mesh AI targets, hostname, 32 KiB file round trips, unknown IP refused", flush=True)

    if relay_mode:
        stop(relay_proc)
        ready("a", "c", "offline")
        ready("c", "a", "offline")
        cmd("a", binary, "check", VIP["c"], denied=True)
        cmd("a", "ping", "-n", "-W", "1", "-c", "1", VIP["c"], denied=True)
        for node, other in (("a", "b"), ("c", "b")):
            ready(node, other, "direct")
            exchange(node, other)
        relay_proc = relay()
        all_online()
        exchange("a", "c")
        print("PASS: relay loss affects only A-C; same relay identity restores connectivity", flush=True)

    mesh("c", "down")
    wait("C route cleanup", lambda: routes("c") == baseline["c"])
    ready("a", "c", "offline")
    ready("b", "c", "offline")
    exchange("a", "b")
    exchange("b", "a")
    mesh("c", "up")
    all_online()
    exchange("a", "c")
    print("PASS: C offline, A-B still direct and usable, C recovered", flush=True)

    mesh("b", "share", VIP["a"], GRANT)
    ready("a", "b", check=lambda p: p["Offered"] == [GRANT])
    ready("c", "b")
    assert not peers("c")[VIP["b"]].get("Offered")
    mesh("c", "accept", VIP["b"], GRANT, denied=True)
    ready("a", "b", check=lambda p: p["Active"] == [GRANT])
    exchange("a", SERVER, "192.168.10.25")
    mesh("a", "share", VIP["c"], GRANT, denied=True)
    unavailable("a", "192.168.252.18")
    unavailable("c", SERVER)
    print("PASS: only A reaches office server through B; C denied; adjacent IP excluded", flush=True)

    def both_grants():
        for other, grant in (("b", GRANT), ("c", NAS_GRANT)):
            ready("a", other, check=lambda p: p["Active"] == [grant])
        assert not peers("b")[VIP["c"]].get("Offered")
        unavailable("b", NAS)
        unavailable("c", SERVER)
        with ThreadPoolExecutor(max_workers=2) as pool:
            office = pool.submit(exchange, "a", SERVER, "192.168.10.25")
            storage = pool.submit(exchange, "a", NAS, "192.168.23.1")
            office.result()
            storage.result()

    mesh("c", "share", VIP["a"], NAS_GRANT)
    ready("a", "c", check=lambda p: p["Offered"] == [NAS_GRANT])
    all_online()
    both_grants()
    print("PASS: simultaneous B and C grants to A, concurrent access, no cross-grants", flush=True)

    if os.getenv("XNET_SCREENSHOTS") and os.getenv("XNET_TEST_PIPE"):
        argv, env = command("a", os.environ["XNET_TEST_PIPE"], "-test.run=^TestLiveNative$")
        env.update(XNET_NATIVE_SHOTS=os.environ["XNET_SCREENSHOTS"], XNET_NATIVE_MODE="mesh")
        subprocess.run(argv, env=env, input=cards["b"], text=True, check=True, timeout=60)
    mesh("a", "autostart", "on")
    mesh("a", "drop", VIP["b"], GRANT)
    ready("a", "b", check=lambda p: not p["Active"] and not p["Accepted"])
    unavailable("a", SERVER)
    stop(daemons["a"])
    wait("A exit cleanup", lambda: routes("a") == baseline["a"])
    exchange("b", "c")
    daemon("a")
    all_online()
    assert json.loads(mesh("a", "card"))["Card"] == cards["a"], "identity changed"
    ready("a", "b", check=lambda p: p["Offered"] == [GRANT] and not p["Accepted"] and not p["Active"])
    unavailable("a", SERVER)
    mesh("a", "accept", VIP["b"], GRANT)
    both_grants()
    print("PASS: manual drop persisted through restart and accept restored access", flush=True)
    print("PASS: daemon restart restored identity, peers, both grants and auto-start", flush=True)

    stop(daemons["a"])
    wait("A exit before conflict", lambda: routes("a") == baseline["a"])
    ip("a", "route", "add", GRANT, "dev", "lo")
    daemon("a")
    all_online()
    ready("a", "c", check=lambda p: p["Active"] == [NAS_GRANT])
    wait("conflict warning", lambda: GRANT in status("a")["Problem"])
    assert not peers("a")[VIP["b"]]["Active"]
    assert "dev lo" in ip("a", "route", "get", SERVER)
    exchange("a", NAS, "192.168.23.1")
    exchange("a", "b")
    stop(daemons["a"])
    ip("a", "route", "del", GRANT, "dev", "lo")
    daemon("a")
    all_online()
    both_grants()
    print("PASS: local conflict isolated; other LAN and peer IP still reachable", flush=True)

    mesh("b", "unshare", VIP["a"], GRANT)
    ready("a", "b", check=lambda p: not p["Active"] and not p["Offered"])
    unavailable("a", SERVER)
    ready("a", "c", check=lambda p: p["Active"] == [NAS_GRANT])
    exchange("a", NAS, "192.168.23.1")
    mesh("a", "drop", VIP["b"], GRANT)
    assert not peers("a")[VIP["b"]].get("Accepted")
    mesh("a", "remove", VIP["c"])
    assert set(peers("a")) == {VIP["b"]}
    unavailable("a", NAS)
    ready("a", "b")
    ready("b", "c")
    # The common overlay /24 stays up. The removed peer's packets must
    # be rejected even though its address is still covered by that route.
    for node, other in (("a", "c"), ("c", "a")):
        cmd(node, "ping", "-n", "-W", "1", "-c", "1", VIP[other], denied=True)
    exchange("a", "b")
    exchange("b", "c")
    print("PASS: grant revoked, A-C removed, remaining direct peers usable", flush=True)

    for node in VIP:
        mesh(node, "down")
        wait(f"{node} route cleanup", lambda: routes(node) == baseline[node])
    stop(daemons["a"])
    daemon("a")
    assert not status("a")["Running"] and set(peers("a")) == {VIP["b"]}
    assert routes("a") == baseline["a"]
    print("PASS: all routes restored, explicit down and peer removal survived restart", flush=True)

    if relay_mode:
        # New underlay, no static card endpoints. Establish a direct link via
        # encrypted ICE signaling, then keep it beyond the 7s lease without TCP.
        pair("a", "c", "172.20.3.1", "172.20.3.3")
        for node in ("a", "c"):
            for endpoint in status(node)["Endpoints"] or []:
                mesh(node, "endpoint", "remove", endpoint)
            cards[node] = json.loads(mesh(node, "card"))["Card"]
            baseline[node] = routes(node)
        for node, other in (("a", "c"), ("c", "a")):
            mesh(node, "add", "-", data=cards[other])
            mesh(node, "up")
        ready("a", "c", "direct")
        ready("c", "a", "direct")
        stop(relay_proc)
        wait("both relay clients disconnected", lambda: all(
            not status(n)["Relays"][0]["Online"] for n in ("a", "c")))
        time.sleep(8)
        for node, other in (("a", "c"), ("c", "a")):
            ready(node, other, "direct")
            exchange(node, other)
        for node in ("a", "c"):
            mesh(node, "down")
            wait(f"{node} ICE cleanup", lambda: routes(node) == baseline[node])
        print("PASS: established ICE link without static endpoints survives relay loss", flush=True)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions required; disable Python optimization")
    if len(sys.argv) == 3 and sys.argv[1] == "--inside":
        with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
            run(sys.argv[2], Path(tmp), stack)
    elif len(sys.argv) == 2:
        binary = str(Path(sys.argv[1]).resolve(strict=True))
        sys.exit(subprocess.call(["unshare", "-n", "--", sys.executable,
                                  str(Path(__file__).resolve()), "--inside", binary]))
    else:
        sys.exit("usage: python3 tests/mesh.py ./dist/x-net")
