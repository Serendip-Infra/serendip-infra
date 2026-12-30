"""Does a stamp on the person tell sign-ins apart: in access tokens, refreshed ones and an assistant's?"""
import time
src=open("groups_removal.py").read(); exec(src[:src.index("br=B(); how,k=br.signin(PW)")])
UT="01900000-0000-7000-8000-000000000010"; ut=M.must("GET","/user-types/"+UT); ut["schema"]["serendip_signin"]={"displayName":"Sign-in stamp","required":False,"type":"string"}
M.must("PUT","/user-types/"+UT,{k:ut[k] for k in ("name","ouId","allowSelfRegistration","systemAttributes","schema")})
A=["username","email","groups","serendip_signin"]; TE="urn:ietf:params:oauth:grant-type:token-exchange"
def client(name,grants,secs):
    c=name+"-"+r; M.must("POST","/applications",{"name":c,"type":"browser","ouId":OU,"authFlowId":"01900000-0000-7000-8000-000000000061","allowedUserTypes":["Person"],"inboundAuthConfig":[{"type":"oauth2","config":{"clientId":c,"redirectUris":["https://localhost:3000/cb"],"grantTypes":grants,"responseTypes":["code"],"pkceRequired":True,"tokenEndpointAuthMethod":"none","publicClient":True,"token":{"accessToken":{"userConfig":{"validityPeriod":secs,"attributes":A}}}}}]}); return c
app=client("main",["authorization_code","refresh_token"],3600); mcp=client("assistant",["authorization_code",TE],600)
def stamp(v):
    x=M.must("GET","/users/"+uid)["attributes"]; x["serendip_signin"]=v; M.must("PUT","/users/"+uid,{"type":"Person","ouId":OU,"attributes":x})
def exch(tok): return T(False).call("POST","/oauth2/token",{"grant_type":TE,"client_id":mcp,"subject_token":tok,"subject_token_type":"urn:ietf:params:oauth:token-type:access_token"},form=True,tok=False)
S=lambda t:dec(t).get("serendip_signin")
stamp("1"); how,k=B().signin(PW); ok("a sign-in's token carries the stamp",S(k["access_token"])=="1",how)
g=M.must("POST","/groups",{"name":"later"+r,"ouId":OU}); M.must("POST","/groups/%s/members/add"%g["id"],{"members":[{"id":uid,"type":"user"}]})
stamp("2"); c,j,_=refresh(k); ok("a refreshed token keeps the old stamp",c==200 and S(j["access_token"])=="1",(c,S(j.get("access_token","..")) if c==200 else j))
print("NOTE groups in the refreshed token:",dec(j["access_token"]).get("groups"))
c,x,_=exch(j["access_token"]); ok("an assistant's token from it keeps the old stamp",c==200 and S(x["access_token"])=="1",(c,x if c!=200 else (S(x["access_token"]),"tfid" in dec(x["access_token"]))))
how,k2=B().signin(PW); ok("a new sign-in has the new stamp",S(k2["access_token"])=="2",how); c,x,_=exch(k2["access_token"]); ok("  and so does its assistant's",c==200 and S(x["access_token"])=="2")
c,j,_=refresh(j); ok("refreshed twice: still the old one",c==200 and S(j["access_token"])=="1",c)
st=secrets.token_hex(8); x=M.must("GET","/users/"+uid)["attributes"]; x["serendip_link"]=st; M.must("PUT","/users/"+uid,{"type":"Person","ouId":OU,"attributes":x}); ok("password survives these edits",B().signin(PW)[0]=="password")
s=M.call("POST","/flow/execute",{"flowType":"USER_ONBOARDING","verbose":True})[1]; s=M.call("POST","/flow/execute",{"executionId":s["executionId"],"challengeToken":s["challengeToken"],"action":"make","inputs":{"username":u,"serendip_link":st}})[1]
json.dump({"link":s["data"]["additionalData"]["inviteLink"]},open("link.json","w"))
