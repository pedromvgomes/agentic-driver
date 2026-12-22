#!/bin/bash
# turn.sh CWD BOX SCHEMA INSTRUCTION <claude args>: one `claude -p` process in a clean environment
S=$(cd "$(dirname "$0")/.." && pwd); CWD=$1; export BOX=$2; SCHEMA=$3; INS=$4; shift 4; mkdir -p "$BOX"; cd "$CWD" || exit 9
SET="{\"attribution\":{\"commit\":\"\",\"pr\":\"\",\"sessionUrl\":false},\"hooks\":{\"PreToolUse\":[{\"matcher\":\"Bash\",\"hooks\":[{\"type\":\"command\",\"command\":\"python3 $S/bin/guard.py\",\"timeout\":20,\"onFailure\":\"block\"},{\"type\":\"command\",\"command\":\"agtk guard footers\",\"timeout\":10}]}]}}"
exec env -i HOME="$HOME" USER="$USER" LOGNAME="$USER" PATH="$S/shim:$PATH" TMPDIR="$TMPDIR" LANG=en_US.UTF-8 SSH_AUTH_SOCK="$SSH_AUTH_SOCK" \
 CLAUDE_CONFIG_DIR="$HOME/.claude" BOX="$BOX" REPO=pedromvgomes/agentic-toolkit-factory \
 claude -p --output-format stream-json --verbose --settings "$SET" --setting-sources "" --strict-mcp-config --model opus \
 --permission-mode auto --plugin-dir "$S/plug2/agtk" --add-dir "$S/plug2" \
 --disallowedTools RemoteTrigger,CronCreate,CronDelete,PushNotification,SendToProject,SendToProjectContext,SavePlugin,EnterWorktree,ListAgents,Workflow${MORE_DISALLOWED:+,$MORE_DISALLOWED} \
 --json-schema "$(cat "$SCHEMA")" --append-system-prompt "$(cat "$INS")" "$@" </dev/null
