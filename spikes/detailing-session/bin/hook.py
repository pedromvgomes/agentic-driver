#!/usr/bin/env python3
"""PreToolUse hook: hand a question or plan out as a file, wait for an answer file, else defer.
BOX = exchange folder, WAIT = seconds to wait."""
import json,os,sys,time
box=os.environ["BOX"]; wait=float(os.environ.get("WAIT","0"))
d=json.load(sys.stdin); tid=d["tool_use_id"]; ti=d["tool_input"]
def log(m,**k):
    with open(f"{box}/log.jsonl","a") as f: f.write(json.dumps({"t":time.time(),"m":m,"tool":d["tool_name"],"id":tid,**k})+"\n")
def out(**k):
    print(json.dumps({"hookSpecificOutput":{"hookEventName":"PreToolUse",**k}})); sys.exit(0)
pf=f"{box}/progress.jsonl"; used=f"{box}/progress.used"
if os.environ.get("NEED_PROGRESS") and not os.path.exists(f"{box}/{tid}.request.json"):
    n=len(open(pf).readlines()) if os.path.exists(pf) else 0
    u=int(open(used).read()) if os.path.exists(used) else 0
    if n<=u: log("refused, no progress"); out(permissionDecision="deny",permissionDecisionReason="Call mcp__factory__report_progress first, then make this same call again.")
    open(used,"w").write(str(n))
json.dump(d,open(f"{box}/{tid}.request.json","w"),indent=1); log("asked",wait=wait)
end=time.time()+wait; mono=time.monotonic(); af=f"{box}/{tid}.answer.json"
while True:
    if os.path.exists(af):
        a=json.load(open(af)); log("answered",a=a,mono=time.monotonic()-mono)
        if d["tool_name"]=="ExitPlanMode":
            if a.get("approve"): out(permissionDecision="allow",updatedInput=ti)
            out(permissionDecision="deny",permissionDecisionReason="The user sent the plan back with notes: "+a["notes"])
        qs=ti["questions"]; ans=a["answers"]
        out(permissionDecision="allow",updatedInput={**ti,"answers":{q["question"]:ans[i] for i,q in enumerate(qs)}})
    if time.time()>=end or os.path.exists(f"{box}/save"): log("deferred",mono=time.monotonic()-mono); out(permissionDecision="defer")
    time.sleep(1)
