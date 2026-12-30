"""Exercise the interactive editor with a local stdio ACP fixture."""
import json
import os
from pathlib import Path
import pty
import select
import signal
import subprocess
import sys
import tempfile
import termios
import time


def read_until(fd, marker):
    data = b""
    end = time.monotonic() + 5
    while marker not in data:
        assert select.select([fd], [], [], max(0, end-time.monotonic()))[0], (marker, data[-500:])
        data += os.read(fd, 8192)
    return data


def check(binary):
    peer = Path(__file__).with_name("runtime.py").resolve()
    with tempfile.TemporaryDirectory() as tmp:
        Path(tmp, "acp.json").write_text(json.dumps({"command":sys.executable, "args":[str(peer)]}))
        master, tty = pty.openpty()
        before = termios.tcgetattr(tty)
        p = subprocess.Popen([binary, "chat", "--acp", "acp.json"], cwd=tmp, stdin=tty, stdout=tty, stderr=tty,
                             env={"HOME":tmp, "PATH":os.environ["PATH"], "TERM":"xterm-256color"})
        try:
            prompt = b"Ctrl+J newline"
            assert b"Morph" in read_until(master, prompt)
            os.write(master, "甲丙\x1b[D乙\x05\n第二行\r".encode())
            out = read_until(master, prompt)
            assert "1甲乙丙\r\n第二行".encode() in out and b"Running" in out, out
            os.write(master, b"\x1b[A\r")
            assert "2甲乙丙".encode() in read_until(master, prompt)
            os.write(master, b"\x1b[200~first\rsecond\x1b[201~")
            assert b"second" in read_until(master, prompt)
            os.write(master, b"\x03/new\r")
            assert b"New topic" in read_until(master, prompt)
            os.write(master, b"wait\r")
            read_until(master, b"Running")
            p.send_signal(signal.SIGINT)
            assert b"Stopped" in read_until(master, prompt)
            os.write(master, b"/exit\r")
            assert p.wait(4) == 0 and termios.tcgetattr(tty) == before
        finally:
            if p.poll() is None:
                p.kill()
                p.wait()
            os.close(master)
            os.close(tty)


def live_chat(binary, server, remote=None):
    server.resume.clear()
    server.task,server.log="live-chat",[]
    master,tty=pty.openpty()
    args=[binary,"--config","live-chat.json","--topic","default"]
    env=os.environ.copy()
    if remote:
        args=[binary,"chat","--runtime-url",remote,"--topic","default"]
        env["MISTERMORPH_RUNTIME_TOKEN"]="local-fixture"
    p=subprocess.Popen(args,env=env,stdin=tty,stdout=tty,stderr=tty)
    try:
        prompt=b"Ctrl+J newline"
        read_until(master,prompt)
        os.write(master,b"first\r")
        out=read_until(master,b"partial")
        assert b"private-field" not in out and b"ctx ~" in out,out
        os.write(master,b"added\r")
        read_until(master,"↳ ".encode())
        server.resume.set()
        out=read_until(master,prompt)
        assert b"10/100000" in out and b"ok" in out,out
        assert [m["content"] for m in server.log[-1]["messages"][1:]] == ["first","partial answer","added"]
        os.write(master,b"/new\r")
        read_until(master,prompt)
        os.write(master,b"/topics\r")
        assert b"default" in read_until(master,prompt)
        os.write(master,b"1\r")
        assert b"first" in read_until(master,prompt)
        os.write(master,b"next\r")
        read_until(master,prompt)
        assert [m["content"] for m in server.log[-1]["messages"][1:]] == ["first","partial answer","added","ok","next"]
        os.write(master,b"/exit\r")
        assert p.wait(3)==0
    finally:
        server.resume.set()
        if p.poll() is None:
            p.kill()
            p.wait()
        os.close(master)
        os.close(tty)


if __name__ == "__main__":
    check(Path(sys.argv[1]).resolve())
