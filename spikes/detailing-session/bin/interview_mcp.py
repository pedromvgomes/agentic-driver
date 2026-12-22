#!/usr/bin/env python3
"""interview.py NAME WAIT MAXQ: answers a toy settle-decisions interview from outside and checks the progress line at each question."""
import sys,os,json,subprocess,time,glob
S=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); n,wait,maxq=sys.argv[1],sys.argv[2],int(sys.argv[3])
box=f"{S}/box/{n}"; os.makedirs(box,exist_ok=True); env=dict(os.environ,BOX=box,WAIT=wait,DIR=f"{S}/t0")
base=[f"{S}/bin/run.sh","--setting-sources","","--strict-mcp-config","--model","opus","--permission-prompt-tool","stdio","--plugin-dir",f"{S}/plug2/agtk","--add-dir",f"{S}/plug2","--disallowedTools","Bash,Write,Edit","--append-system-prompt",open(f"{S}/bin/instruction-mcp.txt").read(),"--mcp-config",json.dumps({"mcpServers":{"factory":{"command":"python3","args":[f"{S}/bin/mcp.py"],"env":{"BOX":box}}}}),"--allowedTools","mcp__factory__report_progress"]
T="/agtk:settle-decisions Plan: a command `notes export` for an existing note-taking CLI that writes one person's notes to a folder of Markdown files. The folder here is empty, so ask rather than explore. There are about five open decisions."
i=0; q=0; done=set()
def go(x):
    global i; i+=1
    return subprocess.Popen(base+x,env=env,stdin=subprocess.DEVNULL,stdout=open(f"{S}/out/{n}.{i}.jsonl","w"),stderr=open(f"{S}/out/{n}.{i}.err","w"))
def rd(): return [json.loads(l) for l in open(f"{S}/out/{n}.{i}.jsonl") if l.startswith("{") and l.endswith("}\n")]
p=go(["--",T])
while True:
    for f in glob.glob(f"{box}/*.request.json"):
        tid=os.path.basename(f)[:-13]
        if tid in done: continue
        try:d=json.load(open(f))
        except: continue
        time.sleep(1); done.add(tid); q+=1; L=open(f"{box}/progress.jsonl").readlines() if os.path.exists(f"{box}/progress.jsonl") else []; pr={"reports":len(L),"last":json.loads(L[-1]) if L else None}
        qs=d["tool_input"].get("questions"); print(q,d["tool_name"],"questions:",len(qs) if qs else "-",qs[0]["question"][:110] if qs else "","\n   progress:",json.dumps(pr)[:900],flush=True)
        a={"approve":True} if not qs else {"answers":[x["options"][0]["label"] for x in qs]}
        if q>=maxq and qs: a={"answers":["Take your recommendation for everything still open and close the interview; no plan is needed."]*len(qs)}
        json.dump(a,open(f"{box}/{tid}.answer.json","w"))
    if p.poll() is not None:
        r=[e for e in rd() if e["type"]=="result"][-1]; print("exit",r["stop_reason"],(r["result"] or "")[-250:],flush=True)
        if r["stop_reason"]!="tool_deferred": break
        p=go(["--resume",r["session_id"]])
    time.sleep(.5)
