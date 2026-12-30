"""Groups, own password, removal (after links.py)."""
from lib import *
import time
S=json.load(open("st.json")); uid,u,n,app=S["uid"],S["u"],S["client"],S["app"]; r=secrets.token_hex(3)
def ok(x,b,e=""): print(("PASS " if b else "FAIL ")+x, e)
M=T(False); b=base64.b64encode(("%s:%s-Secret-1"%(n,n)).encode()).decode()
M.tok=M.must("POST","/oauth2/token",{"grant_type":"client_credentials","scope":"system","resource":RES},form=True,tok=False,hdr={"Authorization":"Basic "+b})["access_token"]
def dec(t): p=t.split(".")[1]; return json.loads(base64.urlsafe_b64decode(p+"="*(-len(p)%4)))
class B(T):  # a browser with cookies
    def __init__(s): super().__init__(False); s.ck={}
    def call(s,m,p,body=None,tok=True,form=False,hdr=None):
        h=dict(hdr or {});
        if s.ck: h["Cookie"]="; ".join("%s=%s"%x for x in s.ck.items())
        c,j,hh=super().call(m,p,body,tok,form,h)
        for k in hh.get_all("Set-Cookie") or []:
            a,v=k.split(";")[0].split("=",1); s.ck[a]=v
        return c,j,hh
    def signin(s,pw=None):
        st=s.start(app)
        if sub(st): return "silent",s.tokens(st,st)
        if not pw or st.get("code"): return "asked",st
        d=s.step(st,{"username":u,"password":pw},(st["data"].get("actions") or [{}])[0].get("ref"))
        return ("password",s.tokens(st,d)) if sub(d) else ("refused",d)
def refresh(k): return T(False).call("POST","/oauth2/token",{"grant_type":"refresh_token","client_id":app,"refresh_token":k["refresh_token"]},form=True,tok=False)
PW="Ann#Password2"
br=B(); how,k=br.signin(PW); print("first:",how,"claims:",sorted(dec(k["access_token"])))
ok("second sign-in is silent (SSO)",br.signin()[0]=="silent")
c1=dec(k["access_token"]); time.sleep(1); c,j,_=refresh(k); k=j; c2=dec(j["access_token"]); ok("refresh keeps the sign-in family",c==200 and c1.get("tfid")==c2.get("tfid"),(c1.get("tfid"),c1["iat"],c2["iat"]))
f=c1.get("tfid");
if f: print("  family's own time - iat (s):",int(f.replace("-","")[:12],16)/1000-c1["iat"])
# groups
g=M.must("POST","/groups",{"name":"devs"+r,"description":"d","ouId":OU}); print("group:",json.dumps(g)[:250])
M.must("POST","/groups/%s/members/add"%g["id"],{"members":[{"id":uid,"type":"user"}]})
ok("same group name refused",M.call("POST","/groups",{"name":"devs"+r,"ouId":OU})[0]>=400)
print("member list:",json.dumps(M.call("GET","/groups/%s/members"%g["id"])[1])[:260]); print("user groups:",json.dumps(M.call("GET","/users/%s/groups"%uid)[1])[:260])
# end sessions flow
h="serendip-signout-"+r
c,j,_=M.call("POST","/flows",{"name":h,"handle":h,"flowType":"ADMINISTRATION","nodes":[{"id":"start","type":"START","onSuccess":"perm"},{"id":"perm","type":"TASK_EXECUTION","properties":{"requiredScopes":["system:user"]},"executor":{"name":"PermissionValidator"},"onSuccess":"plan"},
 {"id":"plan","type":"TASK_EXECUTION","executor":{"name":"PreDeleteExecutor","mode":"revoke_all"},"onSuccess":"sess"},{"id":"sess","type":"TASK_EXECUTION","executor":{"name":"SessionRevocationExecutor"},"onSuccess":"end"},{"id":"end","type":"END"}]})
ok("sign-out flow accepted",c<300,j if c>=300 else "")
fid=j.get("id"); c,s,_=M.call("POST","/flow/execute",{"flowId":fid,"inputs":{"subject":uid}}); ok("sign-out flow runs",s.get("flowStatus")=="COMPLETE",(c,brief(s)))
ok("a stranger can't run it",T(False).call("POST","/flow/execute",{"flowId":fid,"inputs":{"subject":uid}})[1].get("flowStatus")!="COMPLETE")
x=br.signin(); ok("browser is asked for the password again",x[0]=="asked",x[0])
c,j,_=refresh(k); print("NOTE old refresh token after it:",c,j.get("error"))
if c==200: k=j
br=B(); how,k2=br.signin(PW); ok("can sign in again",how=="password",how); ok("groups in token now",("devs"+r) in str(dec(k2["access_token"]).get("groups")),dec(k2["access_token"]).get("groups"))
# own password with own token
Me=T(False); Me.tok=k2["access_token"]
c,j,_=Me.call("POST","/users/me/update-credentials",{"attributes":{"password":"Ann#Password3"}}); ok("own password by own token",c<300,(c,j))
c,j,_=refresh(k2); ok("older refresh refused after a password change",c>=400,(c,j.get("error")))
ok("silent sign-in still open in that browser",br.signin()[0]=="silent","(so end sessions too)")
c,j,_=M.call("POST","/users/%s/update-credentials"%uid,{"credentials":{"password":"Ann#Password4"}}); print("admin sets password:",c,str(j)[:200])
# app links on the sign-in page
apps=M.must("GET","/applications")["applications"]; aid=[a["id"] for a in apps if a.get("clientId")==app][0]
c,j,_=T(False).call("GET","/flow/meta?type=APP&id="+aid,tok=False); print("meta:",c,json.dumps(j)[:500])
# delete
dc,ds,_=M.call("POST","/flow/execute",{"flowId":"01900000-0000-7000-8000-000000000077","inputs":{"subject":uid}}); ok("removal flow",ds.get("flowStatus")=="COMPLETE",brief(ds))
ok("person gone",M.call("GET","/users/"+uid)[0]==404); br2=B(); ok("can't sign in",br2.signin("Ann#Password4")[0]=="refused"); print("group members after:",M.call("GET","/groups/%s/members"%g["id"])[1])
ok("group deleted",M.call("DELETE","/groups/"+g["id"])[0]<300)
