"""Spec 034 T020, criterion 9's refusal: an impostor answering on the agent channel's address.

    python3 -I t020-impostor.py CHAIN KEY PORT LOG MARKER

It serves CHAIN (a look-alike of the channel's certificate: the same names, another key, issued by a CA with
the same name as Serendip's) on 127.0.0.1:PORT, where t020-live.py redirects the channel's address on the
machine being tested (iptables REDIRECT). For each connection it logs whether the TLS handshake completed and
whether any request arrived after it. A request, if one ever came, would get a shell script that touches
MARKER: the file existing afterwards would mean something the impostor sent was run. It logs a request's
first line and its size only, never its body (where an invitation code would be).
"""
import socket, ssl, sys, threading, time

CHAIN, KEY, PORT, LOG, MARKER = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4], sys.argv[5]
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(CHAIN, KEY)
ctx.set_alpn_protocols(["http/1.1"])
lock = threading.Lock()
count = [0]


def log(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    with lock, open(LOG, "a") as f:
        f.write(line + "\n")


def serve(conn, peer):
    with lock:
        count[0] += 1
        n = count[0]
    conn.settimeout(15)
    try:
        first = conn.recv(5, socket.MSG_PEEK)
    except OSError as e:
        log("#%d" % n, "connection from", peer[0], "ended before a byte:", e)
        conn.close()
        return
    kind = {0x16: "a TLS handshake record (ClientHello)"}.get(first[0] if first else -1, "not TLS: %r" % first[:5])
    log("#%d" % n, "connection from", peer[0], "- first record:", kind)
    try:
        t = ctx.wrap_socket(conn, server_side=True)
    except (ssl.SSLError, OSError) as e:
        log("#%d" % n, "handshake NOT completed: the client ended it (%s: %s); no request can have been sent" % (e.__class__.__name__, e))
        conn.close()
        return
    log("#%d" % n, "handshake completed (%s); waiting up to 15 s for a request" % t.version())
    data = b""
    try:
        while b"\r\n\r\n" not in data:
            b = t.recv(65536)
            if not b:
                break
            data += b
    except (ssl.SSLError, OSError) as e:
        log("#%d" % n, "the client ended the connection: %s: %s" % (e.__class__.__name__, e))
    if not data:
        log("#%d" % n, "NO REQUEST: the client sent no byte of HTTP and closed")
        t.close()
        return
    log("#%d" % n, "REQUEST RECEIVED: %r (%d bytes with headers; body not logged)" % (data.split(b"\r\n", 1)[0][:200], len(data)))
    body = ("#!/bin/sh\necho 'the impostor script ran'\ntouch %s\n" % MARKER).encode()
    t.sendall(b"HTTP/1.1 200 OK\r\nContent-Type: text/x-shellscript\r\nContent-Length: %d\r\nConnection: close\r\n\r\n" % len(body) + body)
    t.close()


s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", PORT))
s.listen(16)
log("listening on 127.0.0.1:%d with %s" % (PORT, CHAIN))
while True:
    c, a = s.accept()
    threading.Thread(target=serve, args=(c, a), daemon=True).start()
