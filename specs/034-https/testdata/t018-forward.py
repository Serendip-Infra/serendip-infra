"""Spec 034 T018: relays 192.168.56.1:80 and :443 (the desktop's VirtualBox
host-only address, which 192-168-56-1.sslip.io resolves to in public DNS) to
127.0.0.1:80 and :443, where kind publishes the gateway. Criterion 12's
address name then works end to end through real DNS, with nothing listening
on the LAN. Bytes are copied as they are: TLS stays end to end.

    python -I t018-forward.py
"""
import socket, threading

LISTEN = "192.168.56.1"


def pipe(a, b):
    try:
        while True:
            data = a.recv(65536)
            if not data:
                break
            b.sendall(data)
    except OSError:
        pass
    finally:
        for s in (a, b):
            try:
                s.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            s.close()


def serve(port):
    ls = socket.create_server((LISTEN, port))
    while True:
        c, _ = ls.accept()
        try:
            u = socket.create_connection(("127.0.0.1", port), timeout=10)
        except OSError:
            c.close()
            continue
        u.settimeout(None)
        threading.Thread(target=pipe, args=(c, u), daemon=True).start()
        threading.Thread(target=pipe, args=(u, c), daemon=True).start()


for p in (80, 443):
    threading.Thread(target=serve, args=(p,), daemon=True).start()
threading.Event().wait()
