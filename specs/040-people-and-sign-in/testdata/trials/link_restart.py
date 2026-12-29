"""Opens link.json's link; with 'make', writes a new one first (after stamp.py)."""
from lib import *
if sys.argv[1:]==["make"]:
    src=open("groups_removal.py").read(); exec(src[:src.index("br=B(); how,k=br.signin(PW)")])
    st=secrets.token_hex(8); x=M.must("GET","/users/"+uid)["attributes"]; x["serendip_link"]=st; M.must("PUT","/users/"+uid,{"type":"Person","ouId":OU,"attributes":x})
    s=M.call("POST","/flow/execute",{"flowType":"USER_ONBOARDING","verbose":True})[1]; s=M.call("POST","/flow/execute",{"executionId":s["executionId"],"challengeToken":s["challengeToken"],"action":"make","inputs":{"username":u,"serendip_link":st}})[1]
    json.dump({"link":s["data"]["additionalData"]["inviteLink"]},open("link.json","w")); print("made",brief(s)); sys.exit()
q=up.parse_qs(up.urlparse(json.load(open("link.json"))["link"]).query); T0=T(False)
c,j,_=T0.call("POST","/flow/execute",{"executionId":q["executionId"][0],"inputs":{"inviteToken":q["inviteToken"][0]}},tok=False); print("open:",c,brief(j))
