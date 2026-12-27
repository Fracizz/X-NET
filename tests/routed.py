"""Linux integration test for routed LANs. Run python3 tests/routed.py ./dist/x-net.

Seven temporary network namespaces (nine with NAT), no host routes or named namespaces.
Only the simulated LAN routers have IP forwarding. Clients have no direct
links to the service hosts on either LAN.
Both clients join one Hub network. Requires the same privileges as
tests/netns.py plus sysctl, no Agent CLI X.
Set XNET_TEST_ICMP=1 to require ICMP to routed and mapped target addresses.
Set XNET_TEST_DIRECT=1 to attach an A-B link and test P2P and fallback.
Set XNET_TEST_NAT=1 for independent user-mode NATs and the Hub's own address
discovery instead of a direct A-B link. Requires slirp4netns 1.3 on PATH.
Set XNET_TEST_PIPE to a "go test -c" binary to set the mapping on the desktop.
"""

import json
import os
import select
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

sys.dont_write_bytecode = True
from netns import HUB, PORT, SCRIPT as HELPER, stop


def run(binary, base, cleanup):
    nodes = {"hub": []}
    nat = os.getenv("XNET_TEST_NAT") == "1"
    direct = nat or os.getenv("XNET_TEST_DIRECT") == "1"
    wan = "ga" if nat else "a"
    uplink = wan + "-hub"
    peerlink = "ga-gb" if nat else "a-b"
    test_pipe = os.getenv("XNET_TEST_PIPE")
    daemons = {}

    def command(node, *args):
        return [*nodes[node], *args], {
            "PATH": os.environ["PATH"], "HOME": str(base), "LANG": "C.UTF-8",
            "XNET_HOME": str(base / node),
            **({} if nat else {"XNET_STUN": ""}),
        }

    def cmd(node, *args, data=""):
        argv, env = command(node, *args)
        result = subprocess.run(argv, env=env, input=data, text=True,
                                capture_output=True, timeout=20)
        if result.returncode:
            raise RuntimeError(f"{node}: {args[:3]} failed: {result.stderr[:500]}")
        return result.stdout.strip()

    def service(node, *args, ready=False):
        argv, env = command(node, *args)
        proc = subprocess.Popen(argv, env=env, start_new_session=True, text=True,
                                stdin=subprocess.DEVNULL,
                                stdout=subprocess.PIPE if ready else subprocess.DEVNULL)
        if ready:
            cleanup.callback(proc.stdout.close)
        cleanup.callback(stop, proc)
        if ready:
            if not select.select([proc.stdout], [], [], 5)[0] or proc.stdout.readline().strip() != "ready":
                raise RuntimeError(f"{node}: test process failed to start")
        return proc

    def wait(read, predicate, process=None):
        deadline = time.monotonic() + 40
        while True:
            value = read()
            if predicate(value):
                return value
            if time.monotonic() >= deadline or (process and process.poll() is not None):
                raise TimeoutError(f"last state: {value}")
            time.sleep(.1)

    def ip(node, *args):
        return cmd(node, "ip", *args)

    def cli(node, *args, data=""):
        return cmd(node, binary, *args, data=data)

    def mesh(node, action, *args):
        """Change what node grants to, or takes from, the other client."""
        cli(node, "mesh", action, addresses["b" if node == "a" else "a"], *args)

    def online(node, predicate=lambda p: True):
        """Wait for the other client and return the state with it as Peer."""
        def read():
            state = json.loads(cli(node, "status"))
            peers = state["Mesh"]["Peers"] or [{}]
            state["Peer"] = {k: peers[0].get(k) or [] for k in ("Offered", "Accepted", "Active")} | {
                k: peers[0].get(k) for k in ("Online", "Path", "PathReason")} | {
                k: peers[0].get(k) or {} for k in ("Suggested", "RouteProblems")}
            return state
        return wait(read, lambda s: s["Mesh"]["VirtualReady"] and s["Peer"]["Online"]
                    and predicate(s["Peer"]))

    def routes(node):
        return sorted(ip(node, "-4", "route", "show", "table", "all").splitlines())

    def pair(left, right, left_ip, right_ip):
        a, b = f"{left}-{right}", f"{right}-{left}"
        ip("hub", "link", "add", a, "type", "veth", "peer", "name", b)
        for node, dev, addr in ((left, a, left_ip), (right, b, right_ip)):
            if node != "hub":
                ip("hub", "link", "set", dev, "netns", pids[node])
            ip(node, "address", "add", addr + "/24", "dev", dev)
            ip(node, "link", "set", dev, "up")

    def exchange(node, target, expected_source, link=None):
        def counters():
            edge = link.split("-")[0]
            stats = json.loads(ip(edge, "-s", "-j", "link", "show", "dev", link))[0]["stats64"]
            return [stats[direction]["bytes"] for direction in ("tx", "rx")]

        if link:
            before = counters()
        cmd(node, sys.executable, HELPER, "--probe", target, expected_source)
        if link:
            # The helper exchanges an 8193-byte TCP payload plus UDP in both
            # directions. Require actual bytes on this path, not just status.
            delta = [end - start for end, start in zip(counters(), before)]
            assert min(delta) >= 8193, f"insufficient traffic on {link}: {delta}"
            print(f"PASS: {link} carried {delta[0]} TX / {delta[1]} RX bytes", flush=True)

    def check_ping(node, target):
        if os.getenv("XNET_TEST_ICMP") == "1":
            cmd(node, "ping", "-n", "-c", "2", "-i", "0.2", "-W", "2", target)
            print(f"PASS: {node} system ping -> {target}", flush=True)

    def isolated(node, target):
        # No other network path should make a false positive possible.
        cmd(node, sys.executable, "-c", """
import errno, socket, sys
for kind in [socket.SOCK_STREAM, socket.SOCK_DGRAM]:
    with socket.socket(type=kind) as sock:
        sock.settimeout(1)
        assert sock.connect_ex((sys.argv[1], int(sys.argv[2]))) == errno.ENETUNREACH
""", target, str(PORT))

    def daemon(node):
        proc = service(node, binary, "daemon")
        wait(lambda: (base / node / ".ipc" / "ctl").is_socket(), bool, proc)
        daemons[node] = proc

    def restart():
        for proc in daemons.values():
            stop(proc)
            assert proc.returncode == 0, f"unclean shutdown: {proc.returncode}"
        for node in ("a", "b"):
            daemon(node)

    def transport(path):
        for node in ("a", "b"):
            online(node, lambda s: s["Path"] == path)

    def desktop(node, mode):
        argv, env = command(node, test_pipe, "-test.run=^TestLiveNative$")
        env.update(XNET_NATIVE_SHOTS=os.getenv("XNET_SCREENSHOTS", ""), XNET_NATIVE_MODE=mode)
        subprocess.run(argv, env=env, input="", text=True, check=True, timeout=30)

    def activated(node, prefix, mapped=None):
        state = online(node, lambda p: p["Active"] == [prefix])
        assert not any(c["CIDR"] == (mapped or prefix) or c["Interface"] == "X-Net"
                       for c in state["Candidates"]), "tunnel route advertised for re-sharing"

    # Refuse to mutate anything unless the caller has created a fresh namespace.
    if os.path.samefile("/proc/self/ns/net", f"/proc/{os.getppid()}/ns/net"):
        raise RuntimeError("missing outer namespace")
    links = json.loads(ip("hub", "-j", "link", "show"))
    if len(links) != 1 or links[0]["ifname"] != "lo" or "UP" in links[0]["flags"]:
        raise RuntimeError("expected an empty outer namespace")
    ip("hub", "link", "set", "lo", "up")
    ip("hub", "address", "add", HUB + "/32", "dev", "lo")
    pids = {}
    gateways = ("ga", "gb") if nat else ()
    for node in ("a", "b", "ra", "rb", "nas", "server", *gateways):
        proc = service("hub", "unshare", "-n", "--", sys.executable, "-c",
                       'import time; print("ready", flush=True); time.sleep(300)', ready=True)
        pids[node] = str(proc.pid)
        nodes[node] = ["nsenter", "-n", "-t", pids[node], "--"]
        ip(node, "link", "set", "lo", "up")

    def attach_nat(client, subnet):
        # slirp creates an isolated client TAP. Each NAT gateway maps UDP and
        # TCP to an external address. Neither gateway has a route to any
        # other private LAN, and there is no A-B link. No netfilter required.
        gateway = "g" + client
        address = subnet + ".2"
        inside = "10.50." + subnet.split(".")[-1]
        pair("hub", gateway, subnet + ".1", address)
        ip(gateway, "route", "add", HUB + "/32", "via", subnet + ".1")
        env = ["env", "LD_LIBRARY_PATH=" + os.getenv("XNET_SLIRP_LIB", "")]
        proc = service(gateway, *env, "slirp4netns", "--netns-type=path", "--configure",
                       "--cidr=" + inside + ".0/24", "--outbound-addr=" + address,
                       "--disable-dns", "--disable-host-loopback", "/proc/" + pids[client] + "/ns/net", "tap0")
        wait(lambda: ip(client, "route", "show", "default"), lambda v: inside + ".2" in v, proc)
        # Keep the isolated client without a catch-all route so the existing
        # pre-authorization and withdrawal checks can assert ENETUNREACH.
        ip(client, "route", "del", "default", "via", inside + ".2")
        ip(client, "route", "add", "198.18.0.0/15", "via", inside + ".2")

    # Both clients have an explicit route to the Hub and an independent LAN.
    office, dst, prefix = "192.168.10.25", "192.168.252.17", "192.168.252.0/24"
    home, nas = "192.168.1.100", "192.168.23.42"
    reverse = nas + "/32"
    for client, subnet, local, gw, target, addr, target_gw, network in [
        ("b", "198.18.2", office, "192.168.10.1", "server", dst, "192.168.252.1", prefix),
        ("a", "198.18.1", home, "192.168.1.1", "nas", nas, "192.168.23.1", "192.168.23.0/24"),
    ]:
        router = "r" + client
        if nat:
            attach_nat(client, subnet)
        else:
            pair("hub", client, subnet + ".1", subnet + ".2")
            ip(client, "route", "add", HUB + "/32", "via", subnet + ".1")
        pair(client, router, local, gw)
        pair(router, target, target_gw, addr)
        cmd(router, "sysctl", "-qw", "net.ipv4.ip_forward=1")
        ip(client, "route", "add", network, "via", gw)
        ip(target, "route", "add", "default", "via", target_gw)
        service(target, sys.executable, HELPER, "--echo", addr, ready=True)
        exchange(client, addr, local)
    if nat:
        # Separate external paths allow checking actual direct vs relay bytes.
        pair("ga", "gb", "198.19.1.1", "198.19.1.2")
        ip("ga", "route", "add", "198.18.2.2/32", "via", "198.19.1.2")
        ip("gb", "route", "add", "198.18.1.2/32", "via", "198.19.1.1")
    elif direct:
        pair("a", "b", "172.20.3.1", "172.20.3.2")
    baseline = {n: routes(n) for n in ("a", "b")}
    isolated("a", dst)
    isolated("b", nas)
    print("PASS: isolated clients on separate LANs; each reaches only its own routed server", flush=True)

    endpoint = HUB + ":16004"
    args = ["hub", "-host", endpoint, "-listen", endpoint, "-data", str(base / "hub.json")]
    admin = cli("hub", *args, "-admin-code")
    hub = service("hub", binary, *args, *(["-stun", "off"] if nat else []))
    wait(lambda: cmd("hub", "ss", "-H", "-lnt"), lambda s: endpoint in s, hub)
    addresses = {}
    for node in ("a", "b"):
        daemon(node)
        code = cli("a", "mesh", "invite") if addresses else admin
        addresses[node] = json.loads(cli(node, "mesh", "join", "-", data=code))["Address"]
    online("a")
    if nat:
        # Without address discovery both sides say what is missing. Once the
        # Hub provides it they connect directly without being restarted.
        for node in ("a", "b"):
            online(node, lambda p: p["Path"] == "relay" and HUB + ":16005" in (p["PathReason"] or ""))
        stop(hub)
        hub = service("hub", binary, *args)
        wait(lambda: cmd("hub", "ss", "-H", "-lntu"), lambda s: endpoint in s and HUB + ":16005" in s, hub)
        for node in ("a", "b"):
            assert not online(node, lambda p: p["Path"] == "direct")["Peer"]["PathReason"]
        print("PASS: missing address discovery is reported, then used once the Hub provides it", flush=True)
    candidates = online("b")["Candidates"]
    assert any(c["CIDR"] == prefix and c["Gateway"] == "192.168.10.1"
               and c["Interface"] == "b-rb" for c in candidates), candidates
    assert any(c["CIDR"] == "192.168.10.0/24" and not c.get("Gateway") for c in candidates)
    print("PASS: office discovered 192.168.10.0/24 and 192.168.252.0/24 via 192.168.10.1", flush=True)

    # A withdrawn acceptance holds even before the first offer arrives.
    mesh("b", "share", prefix)
    activated("a", prefix)
    mesh("a", "drop", prefix)
    online("a", lambda s: s["Offered"] == [prefix] and not s["Active"])
    isolated("a", dst)
    mesh("a", "accept", prefix)
    activated("a", prefix)
    online("b")
    if direct:
        transport("direct")
    if nat:
        for client, other, external in (("a", "b", "198.18.1.2"), ("b", "a", "198.18.2.2")):
            # Require live external mappings and no route between private TAPs.
            peer = json.loads(ip(other, "-j", "-4", "address", "show", "dev", "tap0"))[0]
            isolated(client, peer["addr_info"][0]["local"])
            sockets = cmd("g" + client, "ss", "-H", "-n", "-u", "-a")
            assert external + ":" in sockets, sockets
        print("PASS: independent UDP mappings on both NATs, no private route between clients", flush=True)
    assert "dev X-Net" in ip("a", "route", "get", dst)
    assert "via 192.168.10.1" in ip("b", "route", "get", dst)
    for node, path in (("b", "local"), ("a", "tunnel")):
        result = json.loads(cli(node, "probe", dst, str(PORT)))
        assert result["Reachable"] and result["Path"] == path, result
        closed = json.loads(cli(node, "probe", dst, str(PORT + 1)))
        assert not closed["Reachable"] and closed["Problem"], closed
    exchange("a", dst, office, peerlink if direct else uplink)
    check_ping("a", dst)
    print(f"PASS: home -> {dst}:{PORT} via office router, local/remote TCP probe, "
          f"TCP/UDP payloads and source {office}", flush=True)

    if os.getenv("XNET_TEST_ICMP") == "1":
        # An unused address in the same grant must not elicit a synthetic reply.
        argv, env = command("a", "ping", "-n", "-c", "1", "-W", "3", "192.168.252.18")
        assert subprocess.run(argv, env=env, capture_output=True, timeout=6).returncode == 1
        print("PASS: no ping response from an unassigned address in the same grant", flush=True)

    if direct:
        # The Hub-facing links remain up during the direct-link loss.
        ip(wan, "link", "set", peerlink, "down")
        transport("relay")
        exchange("a", dst, office, uplink)
        ip(wan, "link", "set", peerlink, "up")
        mode = "two user-mode NATs + STUN" if nat else "shared LAN"
        report = base / "report.txt"
        assert cli("a", "diagnose", str(report)) == str(report)
        text = report.read_text()
        assert "path=direct" in text and "path=relay" in text and "xna1." not in text, text[-3000:]
        print(f"PASS: direct P2P ({mode}), loss of direct link, relay fallback with TCP/UDP", flush=True)

    mesh("a", "share", reverse)
    activated("b", reverse)
    activated("a", prefix)
    exchange("b", nas, home)
    check_ping("b", nas)
    exchange("a", dst, office)
    print(f"PASS: simultaneous grants, reverse /32 office -> {nas} TCP/UDP source {home}", flush=True)

    restart()
    activated("a", prefix)
    activated("b", reverse)
    exchange("a", dst, office)
    exchange("b", nas, home)
    print("PASS: both clients restarted, bidirectional grants restored", flush=True)

    # A different host at home now uses the exact same IP as the office server.
    # The echoed client IP distinguishes real home traffic from office traffic.
    alias, mapped = "10.201.252.17", "10.201.252.0/24"
    mesh("a", "drop", prefix)
    online("a", lambda s: not s["Active"])
    isolated("a", dst)
    ip("nas", "address", "add", dst + "/32", "dev", "lo")
    ip("ra", "route", "add", prefix, "via", nas)
    ip("a", "route", "add", prefix, "via", "192.168.1.1")
    service("nas", sys.executable, HELPER, "--echo", dst, ready=True)
    exchange("a", dst, home)
    mesh("a", "accept", prefix)
    online("a", lambda s: "冲突" in s["RouteProblems"].get(prefix, "")
           and s["Suggested"] == {prefix: mapped} and not s["Active"])
    exchange("a", dst, home)
    isolated("a", alias)
    if test_pipe:
        desktop("a", "mapped")
    else:
        mesh("a", "map", prefix, mapped)
    for cycle in range(2):
        if cycle:
            restart()
        activated("a", prefix, mapped)
        activated("b", reverse)
        assert "via 192.168.1.1" in ip("a", "route", "get", dst)
        assert "dev X-Net" in ip("a", "route", "get", alias)
        exchange("a", dst, home)
        exchange("a", alias, office)
        check_ping("a", alias)
        exchange("b", nas, home)
        for port, reachable in ((PORT, True), (PORT + 1, False)):
            result = json.loads(cli("a", "probe", alias, str(port)))
            assert result["Path"] == "tunnel" and result["Reachable"] == reachable, result
    print(f"PASS: home {dst} and office {alias} -> {dst}, verified by source address"
          " before and after restart", flush=True)

    mesh("b", "unshare", prefix)
    online("a", lambda s: not s["Active"] and not s["Offered"])
    isolated("a", alias)
    exchange("a", dst, home)
    ip("a", "route", "del", prefix, "via", "192.168.1.1")
    isolated("a", dst)
    activated("b", reverse)
    exchange("b", nas, home)
    mesh("b", "drop", reverse)
    online("b", lambda s: not s["Active"] and s["Offered"] == [reverse])
    isolated("b", nas)
    print("PASS: unshare removes forward access only, drop removes reverse access", flush=True)

    restart()
    online("a", lambda s: not s["Active"] and not s["Offered"])
    online("b", lambda s: s["Offered"] == [reverse] and not s["Active"] and not s["Accepted"])
    isolated("a", alias)
    isolated("b", nas)
    print("PASS: revoked and dropped grants remain inactive after restart", flush=True)

    # Common office case: no explicit remote subnet in the route table.
    # Only the default router knows how to reach the server. Discovering the
    # default must never turn it into an implicit all-network grant.
    mesh("a", "map", prefix, "off")
    mesh("a", "drop", prefix)
    online("a", lambda s: not s["Accepted"])
    ip("b", "route", "del", prefix, "via", "192.168.10.1")
    ip("b", "route", "add", "default", "via", "192.168.10.1")
    assert "via 192.168.10.1" in ip("b", "route", "get", dst)
    exchange("b", dst, office)
    candidates = online("b")["Candidates"]
    assert not any(c["CIDR"] in [prefix, "0.0.0.0/0"] for c in candidates)
    host = dst + "/32"
    mesh("b", "share", host)
    activated("a", host)
    online("b")
    exchange("a", dst, office)
    isolated("a", "192.168.252.18")
    mesh("b", "unshare", host)
    online("a", lambda s: not s["Active"])
    isolated("a", dst)
    ip("b", "route", "del", "default", "via", "192.168.10.1")
    ip("b", "route", "add", prefix, "via", "192.168.10.1")
    print("PASS: default-only office gateway, manual host grant, adjacent IP excluded", flush=True)

    for node in baseline:
        cli(node, "mesh", "leave")
        assert routes(node) == baseline[node], f"{node} routes changed after leaving"
    print("PASS: both original routing tables restored", flush=True)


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
        sys.exit("usage: python3 tests/routed.py ./dist/x-net")
