"""Opt-in public relay acceptance. Three isolated TUN clients with independent
slirp NATs. No host route changes. Supply a private XNET_RELAY_TEST_FILE."""
import json
import os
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
from netns import SCRIPT, stop


def run(binary, base, cleanup, code):
    clients = {}
    ips = {n: f"10.89.0.{n}" for n in (1, 2, 3)}

    def service(*args, ready=False, env=None):
        p = subprocess.Popen(args, stdin=subprocess.DEVNULL, env=env,
                             stdout=subprocess.PIPE if ready else subprocess.DEVNULL,
                             text=True, start_new_session=True)
        if ready:
            cleanup.callback(p.stdout.close)
        cleanup.callback(stop, p)
        if ready and (not select.select([p.stdout], [], [], 8)[0] or p.stdout.readline().strip() != "ready"):
            raise RuntimeError("service failed")
        return p

    def wait(check):
        end = time.monotonic() + 45
        while not check():
            if time.monotonic() > end:
                raise TimeoutError("waiting for live mesh")
            time.sleep(.25)

    def cmd(n, *args, data=""):
        prefix, env = clients[n]
        return subprocess.run([*prefix, *args], env=env, check=True, timeout=20,
                              input=data, text=True, stdout=subprocess.PIPE).stdout

    def mesh(n, *args, data=""):
        return json.loads(cmd(n, binary, "mesh", *args, data=data))

    cards = {}
    for n in ips:
        ns = service("unshare", "-n", "--", sys.executable, "-c",
                     'import time; print("ready",flush=True); time.sleep(300)', ready=True)
        path = f"/proc/{ns.pid}/ns/net"
        if os.path.samefile(path, "/proc/self/ns/net"):
            raise RuntimeError("missing namespace isolation")
        prefix = ["nsenter", "--net=" + path, "--"]
        env = {"PATH": os.environ["PATH"], "HOME": str(base), "XNET_HOME": str(base / str(n)),
               "XNET_RELAY_ONLY": "1", "XNET_STUN": ""}
        clients[n] = prefix, env
        service("slirp4netns", "--netns-type=path", "--configure", "--disable-host-loopback",
                "--disable-dns", path, "tap0",
                env=dict(os.environ, LD_LIBRARY_PATH=os.getenv("XNET_SLIRP_LIB", "")))
        wait(lambda: cmd(n, "ip", "route", "show", "default").strip())
        cmd(n, "ip", "link", "set", "lo", "up")
        service(*prefix, binary, "daemon", env=env)
        wait(lambda: subprocess.run([*prefix, binary, "status"], env=env,
                                    capture_output=True, timeout=8).returncode == 0)
        mesh(n, "init", f"test-{n}", ips[n])
        mesh(n, "relay", "add", "-", data=code)
        cards[n] = mesh(n, "card")["Card"]
    for n, other in permutations(ips, 2):
        mesh(n, "add", "-", data=cards[other])
    started = time.monotonic()
    for n in ips:
        mesh(n, "up")

    def ready(n):
        s = mesh(n, "status")
        return (s["VirtualReady"] and s["Relays"][0]["Online"] and len(s["Peers"]) == 2
                and all(p["Online"] and p["Path"] == "relay" for p in s["Peers"]))

    wait(lambda: all(ready(n) for n in ips))
    print(f"Network ready in {time.monotonic() - started:.1f} seconds", flush=True)
    for n in ips:
        prefix, env = clients[n]
        service(*prefix, sys.executable, SCRIPT, "--echo", ips[n], env=env, ready=True)
    print("PASS: three independent NATs, all peers online via TCP relay only", flush=True)

    def exchange(pair):
        n, other = pair
        cmd(n, "ping", "-n", "-c", "1", "-W", "4", ips[other])
        cmd(n, sys.executable, SCRIPT, "--probe", ips[other], ips[n])

    with ThreadPoolExecutor(max_workers=6) as pool:
        list(pool.map(exchange, permutations(ips, 2)))
    print("PASS: all six directions over live relay, ICMP, TCP and UDP with source and payload checks", flush=True)
    mesh(3, "down")
    wait(lambda: not next(p for p in mesh(1, "status")["Peers"] if p["Address"] == ips[3])["Online"])
    exchange((1, 2))
    print("PASS: after third device disconnect, first two still communicate", flush=True)
    for n in (1, 2):
        mesh(n, "down")


if __name__ == "__main__":
    path = Path(os.environ["XNET_RELAY_TEST_FILE"])
    if not __debug__ or not path.is_file() or path.is_symlink() or path.stat().st_mode & 0o077:
        raise RuntimeError("use a private relay code file and enable assertions")
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        run(str(Path(sys.argv[1]).resolve(strict=True)), Path(tmp), stack, path.read_text().strip())
