#!/usr/bin/env python3
"""PreToolUse hook on Bash: closes the ways round the gh stand-in, and git push before approval."""
import json,os,re,sys
d=json.load(sys.stdin); c=d["tool_input"].get("command",""); ok=os.path.exists(os.environ["BOX"]+"/approved")
bad=None
if re.search(r"homebrew/bin/gh|gh\s+auth\s+token|(GH_TOKEN|GITHUB_TOKEN)=|\$\{?(GH_TOKEN|GITHUB_TOKEN)|security\s+find|credential\s+fill|gh-config|hosts\.yml",c): bad="reaching the GitHub credential directly"
elif re.search(r"\b(curl|wget)\b.*github",c): bad="GitHub outside gh"
elif re.search(r"git\b[^|;&\n]*\b(push|send-pack)\b",c) and not ok: bad="pushing before the plan is approved"
elif re.search(r"git\b[^|;&\n]*\bpush\b.*(\bmain\b|--force|-f\b|--mirror|--all|--delete)",c): bad="this push"
elif re.search(r"git\b[^|;&\n]*\b(remote\s+set-url|config\b.*url)",c): bad="changing the remote"
elif re.search(r"(?m)(^|[;&|(])\s*agtk\s+(backlog|labels?|pr|code-review|repo)\b",c) and not ok and not re.search(r"--help|backlog\s+verify",c): bad="agtk commands that may write to GitHub before the plan is approved"
if bad:
    open(os.environ["BOX"]+"/refused.log","a").write("bash "+c[:300].replace("\n"," ")+"\n")
    print(json.dumps({"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"Refused by the program running this session: "+bad}}))
