"""Send three STUN binding requests to one explicitly selected X-Net endpoint."""
import ipaddress
import secrets
import socket
import struct
import sys
import time

def verify(host, port):
    cookie = 0x2112A442
    target = (str(ipaddress.IPv4Address(host)), int(port))
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(4)
        sock.connect(target)
        for attempt in range(3):
            txn = secrets.token_bytes(12)
            start = time.monotonic()
            sock.send(struct.pack("!HHI12s", 1, 0, cookie, txn))
            result = sock.recv(512)
            kind, length, magic, check = struct.unpack("!HHI12s", result[:20])
            assert kind == 257 and magic == cookie and check == txn and len(result) == length + 20
            attr, size, family, xport, xip = struct.unpack("!HHHHI", result[20:32])
            assert (attr, size, family) == (0x20, 8, 1)
            mapped = ipaddress.IPv4Address(cookie ^ xip)
            assert not mapped.is_unspecified and (xport ^ (cookie >> 16)) != 0
            print(f"PASS: verified STUN binding {attempt+1}, RTT {(time.monotonic()-start)*1000:.1f} ms")

if __name__ == "__main__":
    if not __debug__ or len(sys.argv)!=3:
        sys.exit("usage: python3 tests/stun.py <IPv4> <port>")
    verify(*sys.argv[1:])
