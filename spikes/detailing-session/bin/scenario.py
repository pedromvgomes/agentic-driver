#!/usr/bin/env python3
"""scenario.py NAME WAIT ANSWER_AFTER RESUME_AFTER  (seconds, from the question). Drives one session from outside."""
import sys,os,json,subprocess,time,glob
S=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); n,wait,ans,res=sys.argv[1],*map(float,sys.argv[2:5])
box=f"{S}/box/{n}"; os.makedirs(box,exist_ok=True)
P=("Do these steps in order. 1) Use the AskUserQuestion tool to ask whether the greeting should be formal or casual. "
"2) Call EnterPlanMode, write a two-line plan for a greeting file, and submit it with ExitPlanMode. If it comes back with notes, revise it and submit it again. "
"3) Once approved, do not write any file: reply with one line saying the answer you were given, the notes you were given, and the word DONE.")
import random,uuid
P="Session "+uuid.uuid4().hex+". Ignore this filler list: "+" ".join(random.choice(["amber","birch","cedar","delta","ember","fjord","grove","heron"])+str(random.randint(100,999)) for _ in range(3000))+"\n\n"+P
def note(m,**k): print(json.dumps({"t":time.strftime("%H:%M:%S"),"n":n,"m":m,**k}),flush=True)
def go(i,extra):
    env=dict(os.environ,BOX=box,WAIT=str(wait),DIR=f"{S}/t0")
    return subprocess.Popen([f"{S}/bin/run.sh","--setting-sources","","--strict-mcp-config","--model","haiku","--permission-prompt-tool","stdio",*extra],env=env,stdin=subprocess.DEVNULL,stdout=open(f"{S}/out/{n}.{i}.jsonl","w"),stderr=open(f"{S}/out/{n}.{i}.err","w"))
seen={}; plans=0; i=0; p=go(0,["--",P]); start=time.time(); note("start",pid=p.pid)
def answer(tid,tool):
    global plans
    if tool=="AskUserQuestion": a={"answers":["Casual, but no emoji please"]}
    else:
        plans+=1; a={"notes":"Mention the word pineapple."} if plans==1 else {"approve":True}
    json.dump(a,open(f"{box}/{tid}.answer.json","w")); note("answer",tool=tool,a=a,pid=p.pid,alive=p.poll() is None)
while True:
    for f in glob.glob(f"{box}/*.request.json"):
        tid=os.path.basename(f)[:-13]
        if tid not in seen:
            try:d=json.load(open(f))
            except: continue
            seen[tid]=[time.time(),d["tool_name"],False]; note("asked",tool=d["tool_name"],input=d["tool_input"])
    for tid,v in seen.items():
        first=v[1]=="AskUserQuestion"
        if not v[2] and p.poll() is None and time.time()-v[0]>=(ans if first else 2) and (wait>0): answer(tid,v[1]); v[2]=True
    if p.poll() is not None:
        L=[json.loads(l) for l in open(f"{S}/out/{n}.{i}.jsonl") if l.startswith("{")]; r=[e for e in L if e.get("type")=="result"]; r=r[-1] if r else {}
        note("exit",code=p.returncode,stop=r.get("stop_reason"),result=(r.get("result") or "")[:300],usage={k:r.get("usage",{}).get(k) for k in("cache_read_input_tokens","cache_creation_input_tokens","input_tokens")})
        if r.get("stop_reason")!="tool_deferred": break
        tid=r["deferred_tool_use"]["id"]; v=seen[tid]
        d=(v[0]+res if v[1]=="AskUserQuestion" else 0)-time.time()
        if d>0: time.sleep(d)
        if not v[2]: answer(tid,v[1]); v[2]=True
        i+=1; p=go(i,["--resume",r["session_id"]]); note("resumed",pid=p.pid,after=round(time.time()-v[0]))
    time.sleep(1)
note("end",total=round(time.time()-start))
