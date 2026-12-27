"""Check the shipped Windows binaries, including CLI behavior on Windows."""
import ctypes
import json
import os
from pathlib import Path
import struct
import subprocess
import sys
import tempfile


def subsystem(path):
    with path.open("rb") as f:
        f.seek(0x3C)
        offset, = struct.unpack("<I", f.read(4))
        f.seek(offset)
        assert f.read(4) == b"PE\0\0", path
        # PE signature, COFF header, then Subsystem in the optional header.
        f.seek(offset + 4 + 20 + 68)
        return struct.unpack("<H", f.read(2))[0]


def check_pipes(exe):
    with tempfile.TemporaryDirectory() as home:
        def run(*args, data=b""):
            return subprocess.run([exe, *args], input=data, capture_output=True,
                                  env=dict(os.environ, XNET_HOME=home), timeout=10)

        help_result = run("--help")
        assert help_result.returncode == 0 and help_result.stdout.startswith(b"X-Net ")
        assert not help_result.stderr
        if exe.name == "x-net-cli.exe":
            assert run().stdout == help_result.stdout
        empty = run("mesh", "join", "-")
        assert empty.returncode == 1 and not empty.stdout
        assert json.loads(empty.stderr)["error"].startswith("未收到")
        invalid = run("mesh", "join", "-", data=b"invalid\n")
        assert invalid.returncode == 1 and not invalid.stdout
        assert not json.loads(invalid.stderr)["error"].startswith("未收到")


def check_parent_console(exe):
    # This helper runs in its own hidden console. No handles are redirected
    # into the GUI child, so its help text must come via AttachConsole.
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.GetStdHandle.restype = ctypes.c_void_p
    handle = ctypes.c_void_p(kernel.GetStdHandle(-11))
    subprocess.run([exe, "--help"], check=True, timeout=10)
    text = ctypes.create_unicode_buffer(80)
    count = ctypes.c_uint()
    if not kernel.ReadConsoleOutputCharacterW(handle, text, 80, 0, ctypes.byref(count)):
        raise ctypes.WinError(ctypes.get_last_error())
    assert "X-Net " in text[:count.value]


if __name__ == "__main__":
    directory = Path(sys.argv[1]).resolve()
    desktop, cli = directory / "x-net.exe", directory / "x-net-cli.exe"
    if "--console" in sys.argv:
        check_parent_console(desktop)
        sys.exit(0)
    assert subsystem(desktop) == 2, "x-net.exe must use the Windows GUI subsystem"
    assert subsystem(cli) == 3, "x-net-cli.exe must use the console subsystem"
    if os.name == "nt":
        check_pipes(desktop)
        check_pipes(cli)
        startup = subprocess.STARTUPINFO()
        startup.dwFlags = subprocess.STARTF_USESHOWWINDOW
        startup.wShowWindow = subprocess.SW_HIDE
        subprocess.run([sys.executable, __file__, directory, "--console"], check=True,
                       startupinfo=startup, creationflags=subprocess.CREATE_NEW_CONSOLE, timeout=20)
        print("Windows CLI pipes, exit codes and parent console OK")
    print("Windows PE subsystems OK")
