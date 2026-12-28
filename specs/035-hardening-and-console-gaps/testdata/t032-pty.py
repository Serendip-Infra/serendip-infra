"""Spec 035 T032: a person at `serendip deployments terminal`, on Linux: the CLI in a
pseudo-terminal, typed at and read as a screen would be. Runs in a container (t032-live.py
starts it); prints one JSON line per check.

    python t032-pty.py DEPLOYMENT [cut]     (cut: opens one, and says how it ended; SERENDIP_SERVER, SERENDIP_TOKEN set)
"""
import fcntl, json, os, pty, select, signal, struct, sys, termios, time


class Screen:
    def __init__(self, *extra, cols=100, rows=30):
        self.out, self.pid, self.fd = b"", *pty.fork()
        if self.pid == 0:
            plain = [] if os.environ["SERENDIP_SERVER"].startswith("https:") else ["--insecure"]
            os.execv(os.environ.get("SERENDIP_CLI", "/bed/serendip-linux"), ["serendip", *plain, "deployments", "terminal", sys.argv[1], *extra])
        self.size(cols, rows)

    def size(self, cols, rows):
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

    def type(self, s):
        os.write(self.fd, s.encode())

    def sees(self, what, limit=15):
        """Whether the screen shows it, from here on."""
        end = time.time() + limit
        while what.encode() not in self.out:
            if time.time() > end or not self.more(end - time.time()):
                return False
        self.out = self.out.split(what.encode(), 1)[1]
        return True

    def more(self, wait):
        if select.select([self.fd], [], [], max(0, wait))[0]:
            try:
                b = os.read(self.fd, 65536)
            except OSError:
                return False
            self.out += b
            return bool(b)
        return False

    def ends(self, limit=40):
        end = time.time() + limit
        while time.time() < end and self.more(end - time.time()):
            pass
        return os.waitstatus_to_exitcode(os.waitpid(self.pid, 0)[1])


def check(what, ok, more=""):
    print(json.dumps([bool(ok), what, str(more)[-300:]]), flush=True)


if sys.argv[2:] == ["cut"]:
    s = Screen()
    check("open", s.sees("what you type and see isn't") and s.sees("#"), s.out)
    t = time.time()
    code = s.ends(150)
    print(json.dumps([True, "ended", [code, round(time.time() - t), s.out.decode("utf-8", "replace")[-200:]]]), flush=True)
    sys.exit()

s = Screen()
check("connected, and told what is recorded", s.sees("what you type and see isn't"))
s.type("stty size; echo mark-$((40+2))\r")
check("the shell has the screen's size", s.sees("30 100"), s.out)
check("a command's output", s.sees("mark-42"))
s.size(132, 43)
time.sleep(2)
s.type("stty size\r")
check("a new size reaches it", s.sees("43 132"), s.out)
s.type("sleep 100; echo not-reached\r")
time.sleep(1)
t = time.time()
s.type("\x03")
time.sleep(.5)
s.type("echo back-$((1+1))\r")
check("Ctrl+C stops the command, not the terminal", s.sees("back-2", 5) and time.time() - t < 6, s.out)
s.type("cd /tmp && vi t032.txt\r")
check("vi draws the whole screen", s.sees("~") and s.sees("t032.txt"), s.out)
s.type("ihello from vi é\x1b")
time.sleep(1)
s.type(":wq\r")
time.sleep(1)
s.type("cat t032.txt; wc -c < t032.txt; rm t032.txt\r")
check("vi wrote the file", s.sees("hello from vi é") and s.sees("17"), s.out)
s.type("seq 1 20000 | tail -c 20000 | md5sum; seq 1 20000; echo done-$((3+4))\r")
check("a lot of output comes whole", s.sees("19999") and s.sees("20000") and s.sees("done-7"), s.out)
s.type("exit\r")
code = s.ends()
check("exit ends it", code == 0 and b"The shell ended." in s.out, (code, s.out))

s = Screen()
s.sees("/ #")
s.type("sleep 4321 &\r")
time.sleep(1)
os.kill(s.pid, signal.SIGKILL)      # the CLI is gone without a word
os.waitpid(s.pid, 0)
check("a CLI that dies", True)
