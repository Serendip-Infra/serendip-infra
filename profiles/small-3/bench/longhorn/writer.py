"""The trial's app: says a record is saved only after fsync (spec 032 T002).

Appends numbered records to /data/log and fsyncs each one, then tells the
ledger, which runs on a machine that isn't killed. Every 50th record also
makes a 1 MiB file, with its checksum in the record. At start it reads
everything back, reports what it found, and carries on from there.
"""
import hashlib, json, os, time, urllib.request

DATA, LEDGER, NODE = "/data", os.environ["LEDGER"], os.environ["NODE"]
LOG = DATA + "/log"


def tell(**msg):
    body = json.dumps(dict(msg, node=NODE)).encode()
    while True:
        try:
            urllib.request.urlopen(LEDGER, body, timeout=3).read()
            return
        except OSError:
            time.sleep(0.5)


def line(seq, blob):
    head = "%d %s" % (seq, blob)
    return head + " " + hashlib.sha256(head.encode()).hexdigest()


def read_back():
    last, bad = 0, []
    if not os.path.exists(LOG):
        return 0, bad, 0
    raw = open(LOG, "rb").read()
    good = 0
    for rec in raw.split(b"\n")[:-1]:
        text = rec.decode("ascii", "replace")
        part = text.split(" ")
        if len(part) != 3 or not part[0].isdigit() or line(int(part[0]), part[1]) != text:
            bad.append("damaged record after %d" % last)
            break
        if int(part[0]) != last + 1:
            bad.append("gap after %d" % last)
            break
        if part[1] != "-":
            try:
                blob = open("%s/blob-%s" % (DATA, part[0]), "rb").read()
            except OSError as err:
                blob = b""
                bad.append("blob %s: %s" % (part[0], err))
            if hashlib.sha256(blob).hexdigest() != part[1]:
                bad.append("blob %s has the wrong checksum" % part[0])
        last = int(part[0])
        good += len(rec) + 1
    return last, bad, good


def sync_dir():
    fd = os.open(DATA, os.O_RDONLY)
    os.fsync(fd)
    os.close(fd)


last, bad, good = read_back()
tell(event="start", last=last, bad=bad)
if os.path.exists(LOG):
    os.truncate(LOG, good)  # an unfinished, never acknowledged record
out = open(LOG, "ab")
sync_dir()
seq = last
while True:
    seq += 1
    digest = "-"
    if seq % 50 == 0:
        blob = os.urandom(1 << 20)
        digest = hashlib.sha256(blob).hexdigest()
        with open("%s/blob-%d" % (DATA, seq), "wb") as f:
            f.write(blob)
            f.flush()
            os.fsync(f.fileno())
        sync_dir()
    out.write((line(seq, digest) + "\n").encode())
    out.flush()
    os.fsync(out.fileno())
    tell(event="saved", seq=seq)
    time.sleep(0.05)
