#!/usr/bin/env python3
"""drive.py NAME CWD [--start PROMPT | --say TEXT] [--auto N]: one turn, or up to N more turns answered with the recommended option.
State is kept in box/NAME/state.json; every turn's stream is out/NAME.K.jsonl and its measures a line of out/NAME.turns.jsonl."""
import argparse,json,os,re,subprocess,sys,time
S=os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
ap=argparse.ArgumentParser(); ap.add_argument("name"); ap.add_argument("cwd"); ap.add_argument("--start"); ap.add_argument("--say"); ap.add_argument("--auto",type=int,default=0); ap.add_argument("--schema",default=S+"/bin/schema-ifthen.json"); ap.add_argument("--instruction",default=S+"/bin/instruction.txt")
a=ap.parse_args(); box=f"{S}/box/{a.name}"; os.makedirs(box,exist_ok=True); sf=box+"/state.json"
st=json.load(open(sf)) if os.path.exists(sf) else {"n":0,"sid":None,"last":None}

def valid(o):
    if not isinstance(o,dict): return ["not an object"]
    e=[]
    if o.get("status") not in("question","plan","done"): e.append("status")
    p=o.get("progress")
    if not isinstance(p,dict) or not all(k in p for k in("step","settled","left_estimate")): e.append("progress")
    q=o.get("question")
    if o.get("status")=="question" and not (isinstance(q,dict) and all(k in q for k in("text","header","options","multiSelect"))): e.append("question missing")
    if o.get("status")=="plan" and not o.get("plan"): e.append("plan missing")
    if o.get("status")!="question" and q: e.append("question present on "+str(o.get("status")))
    if o.get("status")!="plan" and o.get("plan"): e.append("plan present on "+str(o.get("status")))
    return e

def turn(prompt):
    st["n"]+=1; n=st["n"]; out=f"{S}/out/{a.name}.{n}.jsonl"
    args=[f"{S}/bin/turn.sh",a.cwd,box,a.schema,a.instruction]+(["--resume",st["sid"]] if st["sid"] else [])+["--",prompt]
    t=time.time(); code=subprocess.call(args,stdout=open(out,"w"),stderr=open(out[:-5]+"err","w")); t=time.time()-t
    ev=[json.loads(l) for l in open(out) if l.startswith("{")]
    res=[e for e in ev if e["type"]=="result"]; r=res[-1] if res else {}
    tools=[];texts=[];so_calls=[];usage=None;errs=[];open_tasks={};timeline=[]
    for i,e in enumerate(ev):
        top=not e.get("parent_tool_use_id")
        if e["type"]=="assistant":
            m=e["message"]
            if top and usage is None: u=m["usage"]; usage={k:u.get(k) for k in("input_tokens","cache_read_input_tokens","cache_creation_input_tokens")}
            for c in m["content"]:
                if c["type"]=="tool_use":
                    inp=c.get("input") or {}
                    tools.append({"tool":c["name"],"top":top,**{k:inp[k] for k in("skill","subagent_type","run_in_background","query") if k in inp}})
                    if c["name"]=="StructuredOutput": so_calls.append(inp)
                elif c["type"]=="text" and top: texts.append(c["text"])
        if e["type"]=="user" and isinstance(e["message"]["content"],list):
            for c in e["message"]["content"]:
                if c.get("type")=="tool_result" and c.get("is_error"): errs.append(json.dumps(c.get("content"))[:300])
        if e["type"]=="system" and e.get("subtype") in("task_started","task_notification","task_updated"):
            timeline.append([i,e["subtype"],e.get("task_id"),e.get("status") or (e.get("patch") or {}).get("status"),e.get("task_type")])
            if e["subtype"]=="task_started": open_tasks[e["task_id"]]=e.get("task_type")
            elif (e.get("status") or (e.get("patch") or {}).get("status")) in("completed","failed","stopped","killed"): open_tasks.pop(e.get("task_id"),None)
        if e["type"]=="result": timeline.append([i,"result",e.get("subtype"),(e.get("structured_output") or {}).get("status"),sorted(open_tasks)])
    each=[{"status":(x.get("structured_output") or {}).get("status"),"num_turns":x.get("num_turns"),"stop_reason":x.get("stop_reason")} for x in res]
    # a background task finishing after the answer adds result events, and the last one can carry no structured output
    o=next((x["structured_output"] for x in reversed(res) if x.get("structured_output")),None); init=next((e for e in ev if e.get("subtype")=="init"),{})
    rec={"n":n,"prompt":prompt[:300],"resumed":bool(st["sid"]),"exit":code,"seconds":round(t),"results":len(res),"each_result":each,"forced":sum("structured-output-enforce" in l for l in open(out)),"subtype":r.get("subtype"),"is_error":r.get("is_error"),"stop_reason":r.get("stop_reason"),"terminal_reason":r.get("terminal_reason"),
      "present":o is not None,"invalid":valid(o) if o is not None else ["absent"],"status":(o or {}).get("status"),"so_calls":len(so_calls),"num_turns":r.get("num_turns"),"cost_usd":r.get("total_cost_usd"),"first_usage":usage,
      "session_id":r.get("session_id"),"same_session":st["sid"] in(None,r.get("session_id")),"model":init.get("model"),"tools_offered":init.get("tools"),"tools":tools,"tool_errors":errs,"denials":r.get("permission_denials"),
      "text":texts,"result_text":(r.get("result") or "")[-1500:],"tasks_open_at_end":open_tasks,"timeline":timeline}
    open(f"{S}/out/{a.name}.turns.jsonl","a").write(json.dumps(rec)+"\n")
    st["sid"]=r.get("session_id") or st["sid"]; st["last"]=o; json.dump(st,open(sf,"w"))
    c={}
    for x in tools: k=("" if x["top"] else "sub:")+x["tool"]+"".join(f"[{x[y]}]" for y in("skill","subagent_type") if y in x); c[k]=c.get(k,0)+1
    print(f"--- turn {n}: exit={code} {rec['subtype']} err={rec['is_error']} stop={rec['stop_reason']} status={rec['status']} invalid={rec['invalid']} so_calls={len(so_calls)} results={len(res)} turns={rec['num_turns']} cost={rec['cost_usd']} {rec['seconds']}s")
    print("usage",usage,"open_tasks",open_tasks or "-"); print("tools",c)
    if errs: print("tool errors",errs[:6])
    if rec["denials"]: print("denials",json.dumps(rec["denials"])[:600])
    if texts: print("text:",json.dumps(texts)[:700])
    if o:
        p=o.get("progress") or {}; print("progress: step=",p.get("step"),"| settled=",len(p.get("settled",[])),"| left=",p.get("left_estimate"))
        if o.get("question"): q=o["question"]; print(f"Q [{q.get('header')}] multi={q.get('multiSelect')}: {q.get('text')}"); [print("  -",x["label"],"::",x["description"][:220]) for x in q.get("options",[])]
        if o.get("plan"): print("plan chars",len(o["plan"]),"\n",o["plan"][:500])
    else: print("result:",rec["result_text"])
    sys.stdout.flush()
    return o

def recommended(q):
    l=[x["label"] for x in q["options"]]; r=[x for x in l if "(recommended)" in x.lower()]
    if not r: print("NOTE no option marked recommended; taking the first")
    return ", ".join(r) if q.get("multiSelect") and r else (r or l)[0]

o=st["last"]
if a.start or a.say: o=turn(a.start or a.say)
for _ in range(a.auto):
    if not o or o.get("status")!="question" or not o.get("question"): break
    s=recommended(o["question"]); print(">> answer:",s); o=turn(s)
