#!/usr/bin/env bash
# The Lead plugin's shell side: everything that needs git, a test command or gh. The JavaScript
# modules cannot run a program; this script is run by the Lead page's command actions and by the
# TurnEnd hook, and shares the page's state.json with them.
#
#   lead.sh scaffold     scan the workspace: areas, test commands, 30 days of Git churn
#   lead.sh debrief      run the objectives' test commands; only their exit codes decide
#   lead.sh check-ci     read the checks of the workers' pull requests (gh pr checks)
#   lead.sh turn-end     TurnEnd hook: note a worker's commit, look at its checks, run what the
#                        Lead asked for
#
# The work is in lead_helper.py (JSON needs more than bash has). Without python3 the actions say
# so and the hook does nothing.
set -u

ROOT="${MORPH_PLUGIN_ROOT:-${CLAUDE_PLUGIN_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}}"
DATA="${MORPH_PLUGIN_DATA:-${CLAUDE_PLUGIN_DATA:-}}"
cmd="${1:-}"

if [ "$cmd" = "turn-end" ]; then
  # Every turn of every conversation ends here: leave at once unless this one is part of an
  # operation (its key is in the state).
  sid="${MISTERMORPH_SESSION_ID:-}"
  [ -n "$sid" ] && [ -n "$DATA" ] && [ -f "$DATA/state.json" ] || exit 0
  grep -qF -- "\"$sid\"" "$DATA/state.json" || exit 0
  command -v python3 >/dev/null 2>&1 || exit 0
else
  if [ -z "$DATA" ]; then
    echo "lead: MORPH_PLUGIN_DATA is not set" >&2
    exit 1
  fi
  if ! command -v python3 >/dev/null 2>&1; then
    echo "lead: python3 is needed to scan the project, run the debrief and read CI; install it and try again" >&2
    exit 1
  fi
fi

exec python3 "$ROOT/hooks/lead_helper.py" "$@"
