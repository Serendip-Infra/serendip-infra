"""Ends a person's browser sign-ins with a flow of ThunderID's own steps (after links.py)."""
import re
src=open("groups_removal.py").read(); exec(src[:src.index("br=B(); how,k=br.signin(PW)")])
cf=M.must("GET","/flows/01900000-0000-7000-8000-000000000068"); print([(x["id"],(x.get("executor") or {}).get("name")) for x in cf["nodes"]])
h="sso-"+r; ff=M.must("POST","/flows",{"name":h,"handle":h,"flowType":"AUTHENTICATION","nodes":cf["nodes"]}); app=M.app("sso",ff["id"]); S0=B(); st=S0.start(app); print("cookies after authorize:",list(S0.ck)); d=S0.step(st,{"username":u,"password":PW},(st["data"].get("actions") or [{}])[0].get("ref")); print("after password:",list(S0.ck),brief(d)); k=S0.tokens(st,d); print("after callback:",list(S0.ck))
st2=S0.start(app); print("second:",brief(st2));
ok("second sign-in is silent",bool(sub(st2)))
def flow(tag,nodes):
    h="so-%s-%s"%(tag,r); c,j,_=M.call("POST","/flows",{"name":h,"handle":h,"flowType":"ADMINISTRATION","nodes":nodes}); print(tag,"flow:",c,"" if c<300 else j["description"]["defaultValue"]); return j.get("id") if c<300 else None
N=lambda perm_fail:[{"id":"start","type":"START","onSuccess":"perm"},dict({"id":"perm","type":"TASK_EXECUTION","properties":{"requiredScopes":["system:user"]},"executor":{"name":"PermissionValidator"},"onSuccess":"plan"},**perm_fail),
 {"id":"plan","type":"TASK_EXECUTION","executor":{"name":"PreDeleteExecutor","mode":"revoke_all"},"onSuccess":"sess"},{"id":"sess","type":"TASK_EXECUTION","executor":{"name":"SessionRevocationExecutor"},"onSuccess":"end"},
 {"id":"crit","type":"TASK_EXECUTION","executor":{"name":"CriteriaRevocationExecutor"},"onSuccess":"end"},{"id":"end","type":"END"}]
nn=N({"onFailure":"no"}); nn.append({"id":"no","type":"PROMPT","prompts":[{"action":{"ref":"x","nextNode":"crit"}}]}); fid=flow("viaprompt",nn)
if fid:
    c,s,_=M.call("POST","/flow/execute",{"flowId":fid,"inputs":{"subject":uid}}); ok("runs",s.get("flowStatus")=="COMPLETE",(c,brief(s)))
    st3=S0.start(app); ok("asked again",not sub(st3),brief(st3))
    c,j,_=refresh(k); print("old refresh token:",c,j.get("error"))
    d=S0.step(st3,{"username":u,"password":PW},(st3["data"].get("actions") or [{}])[0].get("ref")); ok("signs in again",bool(sub(d)),brief(d))
    if sub(d): k=S0.tokens(st3,d); ok("silent again after",bool(sub(S0.start(app)))); c,j,_=refresh(k); ok("new refresh token works",c==200,(c,j.get("error")))
    x=T(False).call("POST","/flow/execute",{"flowId":fid,"inputs":{"subject":uid}})[1];
    if x.get("data",{}).get("actions"): y=T(False).step(x,None,"x"); print("  stranger going on:",brief(y))
    ok("a stranger can't",x.get("flowStatus")!="COMPLETE",brief(x))
