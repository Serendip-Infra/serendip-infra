"""ThunderID's console on this machine only: a proxy that gives back the local address wherever ThunderID names its public one."""
import http.server, http.client, re, ssl, sys
UP=int(sys.argv[1]); PORT=int(sys.argv[2]); PUB=b"https://identity.example.test"; ME=b"http://localhost:%d"%PORT
C=ssl.create_default_context(); C.check_hostname=False; C.verify_mode=ssl.CERT_NONE
class H(http.server.BaseHTTPRequestHandler):
    protocol_version="HTTP/1.1"
    def do(s):
        if s.headers.get("Host")!="localhost:%d"%PORT: s.send_error(421); return
        n=int(s.headers.get("Content-Length") or 0); b=s.rfile.read(n) if n else None
        h={k:v for k,v in s.headers.items() if k.lower() not in ("host","accept-encoding","connection")}; h["Host"]="identity.example.test"
        if h.get("Origin")==ME.decode(): h["Origin"]=PUB.decode()
        c=http.client.HTTPSConnection("127.0.0.1",UP,context=C,timeout=30); c.request(s.command,s.path,b,h); r=c.getresponse(); d=r.read()
        text=any(x in (r.getheader("Content-Type") or "") for x in ("json","javascript","html"))
        if text and ("config.js" in s.path or ".well-known" in s.path): d=d.replace(PUB,ME).replace(b'"issuer":"'+ME,b'"issuer":"'+PUB) # the tokens name the public issuer
        s.send_response(r.status)
        for k,v in r.getheaders():
            if k.lower() in ("transfer-encoding","content-length","connection","strict-transport-security"): continue
            if k.lower()=="content-security-policy": v=v.replace(PUB.decode(),ME.decode())
            if k.lower()=="location": v=re.sub(re.escape(PUB.decode())+r"(:\d+)?",ME.decode(),v)
            s.send_header(k,v)
        s.send_header("Content-Length",str(len(d))); s.end_headers()
        if s.command!="HEAD": s.wfile.write(d)
        print(s.command,s.path.split("?")[0],r.status,file=sys.stderr,flush=True)
    do_GET=do_POST=do_PUT=do_DELETE=do_HEAD=do_OPTIONS=do_PATCH=do
    def log_message(s,*a): pass
http.server.ThreadingHTTPServer(("127.0.0.1",PORT),H).serve_forever()
