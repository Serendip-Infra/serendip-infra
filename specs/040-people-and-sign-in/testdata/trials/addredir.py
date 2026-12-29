"""Lets the console sign in at the tunnel's address (sys.argv[1])."""
from lib import *
import lib
t=T(False); t.base="https://127.0.0.1:18290"; lib.REDIR="https://localhost:8090/console"; t.login(); a="01900000-0000-7000-8000-000000000060"
x=t.must("GET","/applications/"+a); c=x["inboundAuthConfig"][0]["config"]; print(c["redirectUris"]); c["redirectUris"].append(sys.argv[1]); print(t.call("PUT","/applications/"+a,x)[0])
