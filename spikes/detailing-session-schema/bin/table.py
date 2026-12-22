#!/usr/bin/env python3
"""table.py: one markdown row per turn from out/*.turns.jsonl, and the forced question/plan results of multi-result runs."""
import json,glob,os,re
S=os.path.dirname(os.path.dirname(os.path.abspath(__file__))); tot=0
for f in sorted(glob.glob(S+'/out/*.turns.jsonl')):
    rs=[json.loads(l) for l in open(f)]; name=f.split('/')[-1].split('.')[0]; tot+=rs[-1]['cost_usd'] or 0
    print("##",name)
    for r in rs:
        u=r['first_usage'] or {}
        sub=[t.get('subagent_type') or t.get('skill') for t in r['tools'] if t['tool'] in('Agent','Skill')]
        tried=[t['tool'] for t in r['tools'] if t['tool'] in('AskUserQuestion','ExitPlanMode','EnterPlanMode') or (t['tool']=='ToolSearch' and re.search('Ask|PlanMode',str(t.get('query'))))]
        print(f"| {r['n']} | {r['exit']} | {r['subtype']} | {r['is_error']} | {r['stop_reason']} | {r['status']} | {'yes' if not r['invalid'] else r['invalid']} | {r['num_turns']} | {u.get('input_tokens')} | {u.get('cache_read_input_tokens')} | {u.get('cache_creation_input_tokens')} | {(r['cost_usd'] or 0):.2f} | {r['seconds']} |", sub or '', tried or '', 'denials=%d'%len(r['denials']) if r['denials'] else '', '' if r['same_session'] else 'SESSION CHANGED', 'text=%d'%len(r['text']) if r['text'] else '')
    for k in sorted(glob.glob(f"{S}/out/{name}.*.jsonl")):
        if 'turns' in k: continue
        res=[e for e in (json.loads(l) for l in open(k) if l.startswith('{')) if e['type']=='result']
        if len(res)>1: print("multi-result",k.split('/')[-1],[((x.get('structured_output') or {}).get('status'),x.get('num_turns'),((x.get('structured_output') or {}).get('question') or {}).get('text','')[:200]) for x in res])
print("total cost",tot)
