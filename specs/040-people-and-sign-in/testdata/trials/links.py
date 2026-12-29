"""Serendip's own credential, and links to set a password. Run first."""
import time
from lib import *
t=T(False); t.login(); r=secrets.token_hex(3)
def ok(n,b,x=""): print(("PASS " if b else "FAIL ")+n, x if not b or x else "")
RS="01900000-0000-7000-8000-000000000020"
# 1 machine credential
n="serendipd-"+r
a=t.must("POST","/applications",{"name":n,"type":"m2m","ouId":OU,"inboundAuthConfig":[{"type":"oauth2","config":{"clientId":n,"clientSecret":n+"-Secret-1","grantTypes":["client_credentials"],"tokenEndpointAuthMethod":"client_secret_basic"}}]})
role=t.must("POST","/roles",{"name":n,"ouId":OU,"permissions":[{"resourceServerId":RS,"permissions":["system"]}],"assignments":[{"id":a["id"],"type":"app"}]})
def mt(sec=n+"-Secret-1"):
    b=base64.b64encode(("%s:%s"%(n,sec)).encode()).decode()
    return t.call("POST","/oauth2/token",{"grant_type":"client_credentials","scope":"system","resource":RES},form=True,tok=False,hdr={"Authorization":"Basic "+b})
c,j,_=mt(); ok("machine credential gets a token",c==200,(c,j.get("scope"),j.get("expires_in"),j.get("error")))
M=T(False); M.tok=j.get("access_token")
for p in ("/users","/groups","/applications","/flows","/roles","/design/themes","/server-config/flow","/organization-units"):
    c,j,_=M.call("GET",p); ok("  reads "+p,c==200,c)
ok("  wrong secret refused",mt("x")[0]==401)
# 2 person first, link after
ut=M.must("GET","/user-types/01900000-0000-7000-8000-000000000010"); ut["schema"]["serendip_link"]={"displayName":"Link","required":False,"type":"string"}
c,j,_=M.call("PUT","/user-types/"+ut["id"],{k:ut[k] for k in ("name","ouId","allowSelfRegistration","systemAttributes","schema")}); ok("person gets a link stamp field",c==200,(c,j if c!=200 else ""))
I=lambda i,ty="TEXT_INPUT":{"ref":"i_"+i,"identifier":i,"type":ty,"required":True}
nodes=[{"id":"start","type":"START","onSuccess":"perm"},
 {"id":"perm","type":"TASK_EXECUTION","properties":{"requiredScopes":["system:user"]},"executor":{"name":"PermissionValidator"},"onSuccess":"who"},
 {"id":"who","type":"PROMPT","prompts":[{"inputs":[I("username"),I("serendip_link")],"action":{"ref":"make","nextNode":"find"}},{"action":{"ref":"unused","nextNode":"ut"}}]},
 {"id":"ut","type":"TASK_EXECUTION","executor":{"name":"UserTypeResolver"},"onSuccess":"prov"},
 {"id":"prov","type":"TASK_EXECUTION","executor":{"name":"ProvisioningExecutor"},"onSuccess":"end"},
 {"id":"find","type":"TASK_EXECUTION","executor":{"name":"IdentifyingExecutor","inputs":[I("username"),I("serendip_link")]},"onSuccess":"gen"},
 {"id":"gen","type":"TASK_EXECUTION","executor":{"name":"InviteExecutor","mode":"generate"},"onSuccess":"made"},
 # Shows nothing to act on. It starts a new segment, so the link can be opened again until it's used, and works after a restart.
 {"id":"made","type":"PROMPT","meta":{"components":[{"type":"TEXT","id":"made_text","label":"Link made","variant":"HEADING_6"}]},"next":"verify"},
 {"id":"verify","type":"TASK_EXECUTION","executor":{"name":"InviteExecutor","mode":"verify","inputs":[I("inviteToken","HIDDEN")]},"onSuccess":"still"},
 {"id":"still","type":"TASK_EXECUTION","executor":{"name":"IdentifyingExecutor","inputs":[I("username"),I("serendip_link")]},"onSuccess":"pw"},
 {"id":"pw","type":"PROMPT","meta":{"components":[{"type":"BLOCK","id":"b","components":[{"id":"i_password","ref":"password","type":"PASSWORD_INPUT","label":"Password","required":True},{"type":"ACTION","id":"set","label":"Set","variant":"PRIMARY","eventType":"SUBMIT"}]}]},"prompts":[{"inputs":[I("password","PASSWORD_INPUT")],"action":{"ref":"set","nextNode":"again"}}]},
 {"id":"again","type":"TASK_EXECUTION","executor":{"name":"IdentifyingExecutor","inputs":[I("username"),I("serendip_link")]},"onSuccess":"cred"},
 {"id":"cred","type":"TASK_EXECUTION","executor":{"name":"CredentialSetter"},"onSuccess":"end"},{"id":"end","type":"END"}]
h="serendip-link-"+r
c,j,_=M.call("POST","/flows",{"name":h,"handle":h,"flowType":"USER_ONBOARDING","nodes":nodes}); ok("link flow accepted",c<300,(c,j if c>=300 else ""))
if c>=300: sys.exit()
cfg=M.must("GET","/server-config/flow")["writable"]; cfg["userOnboardingFlow"]["defaultHandle"]=h
c,j,_=M.call("PUT","/server-config/flow",cfg); ok("made the default onboarding flow",c<300,(c,j if c>=300 else ""))
u="ann"+r; at={"username":u,"email":u+"@example.com","name":"Ann"}
uid=M.must("POST","/users",{"type":"Person","ouId":OU,"attributes":at})["id"]; print("person made with no password, id known:",uid)
def link():
    st=secrets.token_hex(16); M.must("PUT","/users/"+uid,{"type":"Person","ouId":OU,"attributes":dict(at,serendip_link=st)})
    c,s,_=M.call("POST","/flow/execute",{"flowType":"USER_ONBOARDING","verbose":True}); s=M.call("POST","/flow/execute",{"executionId":s.get("executionId"),"challengeToken":s.get("challengeToken"),"action":"make","inputs":{"username":u,"serendip_link":st}})[1]
    l=((s.get("data") or {}).get("additionalData") or {}).get("inviteLink");
    if not l: print("  no link:",json.dumps(s)[:700])
    return l
P=T(False)
def use(l,pw):
    q=up.parse_qs(up.urlparse(l).query); s=P.step({"executionId":q["executionId"][0]},{"inviteToken":q["inviteToken"][0]}); print("   opened:",brief(s))
    if not s.get("data",{}).get("inputs") or s["data"]["inputs"][0]["identifier"]!="password": return s
    return P.step(s,{"password":pw},"set")
def login(pw):
    app=getattr(login,"app",None)
    if not app:
        app=login.app=M.app("web","01900000-0000-7000-8000-000000000061")
    s=P.start(app);
    if s.get("code"): return s
    act=(s["data"].get("actions") or [{}])[0].get("ref"); s2=P.step(s,{"username":u,"password":pw},act); s2["_s"]=s; return s2
c,j,_=T(False).call("POST","/flow/execute",{"flowType":"USER_ONBOARDING","verbose":True}); ok("a stranger can't start a link",not (j.get("data") or {}).get("inputs"),brief(j))
l1=link(); l2=link(); print("  link:",up.urlparse(l2).path,sorted(up.parse_qs(up.urlparse(l2).query)))
s=use(l1,"Ann#Password1"); ok("earlier link refused",s.get("flowStatus")!="COMPLETE",brief(s))
s=use(l2,"Ann#Password1"); ok("new link sets the password",s.get("flowStatus")=="COMPLETE",brief(s))
s=login("Ann#Password1"); ok("signs in",bool(sub(s)) and sub(s)["sub"]==uid,brief(s))
s=use(l2,"Other#Password1"); ok("used link refused",s.get("flowStatus")!="COMPLETE",brief(s))
l3=link(); ok("reset link made: old password still works",bool(sub(login("Ann#Password1"))))
s=use(l3,"Ann#Password2"); ok("reset done",s.get("flowStatus")=="COMPLETE",brief(s)); ok("old password refused",not sub(login("Ann#Password1"))); ok("new password works",bool(sub(login("Ann#Password2"))))
json.dump({"uid":uid,"u":u,"client":n,"app":login.app},open("st.json","w"))
