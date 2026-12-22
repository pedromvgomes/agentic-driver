#!/bin/bash
# real.sh N <claude args>: one process of the real run; settings files unread, skills by folder, one hour of waiting
S=$(cd "$(dirname "$0")/.." && pwd); N=$1; shift; export BOX=$S/box/${NAME:-real}; mkdir -p "$BOX"; cd "${CWD:-$S/clone}" || exit 9
H="python3 $S/bin"
SET="{\"attribution\":{\"commit\":\"\",\"pr\":\"\",\"sessionUrl\":false},\"hooks\":{\"PreToolUse\":[{\"matcher\":\"AskUserQuestion|ExitPlanMode\",\"hooks\":[{\"type\":\"command\",\"command\":\"$H/hook.py\",\"timeout\":7200}]},{\"matcher\":\"Bash\",\"hooks\":[{\"type\":\"command\",\"command\":\"$H/guard.py\",\"timeout\":20,\"onFailure\":\"block\"},{\"type\":\"command\",\"command\":\"agtk guard footers\",\"timeout\":10}]}]}}"
exec env -i HOME="$HOME" USER="$USER" LOGNAME="$USER" PATH="$S/shim:$PATH" TMPDIR="$TMPDIR" LANG=en_US.UTF-8 SSH_AUTH_SOCK="$SSH_AUTH_SOCK" \
 CLAUDE_CONFIG_DIR=$HOME/.claude BOX="$BOX" REPO="${REPO:-pedromvgomes/agentic-toolkit}" WAIT="${WAIT:-3600}" NEED_PROGRESS=1 \
 claude -p --output-format stream-json --verbose --settings "$SET" --setting-sources "" --strict-mcp-config --model opus \
 --permission-prompt-tool stdio --permission-mode auto --plugin-dir "$S/plug2/agtk" --add-dir "$S/plug2" \
 --mcp-config "{\"mcpServers\":{\"factory\":{\"command\":\"python3\",\"args\":[\"$S/bin/mcp.py\"],\"env\":{\"BOX\":\"$BOX\"}}}}" \
 --allowedTools mcp__factory__report_progress \
 --disallowedTools RemoteTrigger,CronCreate,CronDelete,PushNotification,SendToProject,SendToProjectContext,SavePlugin,EnterWorktree,ListAgents,Workflow \
 --append-system-prompt "$(cat $S/bin/instruction-real.txt)" "$@" </dev/null >"$S/out/${NAME:-real}.$N.jsonl" 2>"$S/out/${NAME:-real}.$N.err"
