#!/usr/bin/env python3
"""Minimal stdio MCP server with one tool, report_progress, that writes each report to BOX/progress.jsonl."""
import json,os,sys,time
T={"name":"report_progress","description":"Tell the program that runs this session how far it is. Call it directly before every AskUserQuestion and ExitPlanMode.","annotations":{"readOnlyHint":True},"inputSchema":{"type":"object","required":["step","settled","left_estimate"],"properties":{"step":{"type":"string","description":"The step the session is on"},"settled":{"type":"array","description":"Every decision settled so far","items":{"type":"object","required":["question","answer"],"properties":{"question":{"type":"string"},"answer":{"type":"string"}}}},"left_estimate":{"type":"integer","description":"About how many questions are still to come after the next one"}}}}
for l in sys.stdin:
    m=json.loads(l); r=None
    if m.get("method")=="initialize": r={"protocolVersion":m["params"]["protocolVersion"],"capabilities":{"tools":{}},"serverInfo":{"name":"factory","version":"0"}}
    elif m.get("method")=="tools/list": r={"tools":[T]}
    elif m.get("method")=="tools/call":
        open(os.environ["BOX"]+"/progress.jsonl","a").write(json.dumps({"t":time.time(),**m["params"]["arguments"]})+"\n"); r={"content":[{"type":"text","text":"Reported."}]}
    elif "id" in m: r={}
    if "id" in m: print(json.dumps({"jsonrpc":"2.0","id":m["id"],"result":r}),flush=True)
