#!/bin/bash
# usage: BOX=dir WAIT=s DIR=cwd [CFG=configdir] run.sh <claude args...>; clean environment, no inherited session variables
S=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$BOX"; cd "$DIR" || exit 9
SET="{\"hooks\":{\"PreToolUse\":[{\"matcher\":\"AskUserQuestion|ExitPlanMode\",\"hooks\":[{\"type\":\"command\",\"command\":\"python3 $S/bin/hook.py\",\"timeout\":${HT:-7200}}]}]}}"
exec env -i HOME="$HOME" USER="$USER" LOGNAME="$USER" PATH="$PATH" TMPDIR="$TMPDIR" LANG=en_US.UTF-8 \
 CLAUDE_CONFIG_DIR="${CFG:-$HOME/.claude}" BOX="$BOX" WAIT="${WAIT:-0}" NEED_PROGRESS="$NEED_PROGRESS" \
 claude -p --output-format stream-json --verbose --settings "$SET" "$@"
