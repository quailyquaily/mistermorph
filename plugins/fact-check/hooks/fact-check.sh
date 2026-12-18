#!/usr/bin/env bash
# Fact check: an answer that states figures, from an agent that looked nothing up, goes back once.
#
#   fact-check.sh start    a message arrived (UserPromptSubmit): forget the last reply's lookups
#                          and keep the message, whose own figures are not the agent's claims
#   fact-check.sh looked   the agent used a tool (PostToolUse): it did not answer from memory alone
#   fact-check.sh stop     the agent is about to answer (Stop): exit 2 sends the answer back with
#                          what is written to standard error as the reason
set -u

[ "${MISTERMORPH_RUN_SOURCE:-chat}" = "chat" ] || exit 0

data="${MORPH_PLUGIN_DATA:-}"
[ -n "$data" ] && [ -n "${MISTERMORPH_BIN:-}" ] || exit 0
# One folder per conversation, named by its key with the awkward characters taken out.
dir="$data/$(printf '%s' "${MISTERMORPH_SESSION_ID:-none}" | tr -c 'A-Za-z0-9_-' '_')"
mkdir -p "$dir" || exit 0
field() { "$MISTERMORPH_BIN" plugins field "$1" 2>/dev/null; }

# What counts as a figure: a percentage, an amount of money, a number with thousands separators,
# a number with a unit, a year.
figures() {
  grep -oE '[0-9]+([.,][0-9]+)*[[:space:]]?(%|％)|[$€£¥][[:space:]]?[0-9]+([.,][0-9]+)*|[0-9]{1,3}(,[0-9]{3})+|[0-9]+([.,][0-9]+)?[[:space:]]?(million|billion|trillion|km|kg|万|亿|億)|(1[5-9]|20)[0-9]{2}' | sort -u
}

case "${1:-}" in
  start)
    rm -f "$dir/looked"
    field prompt > "$dir/prompt"
    ;;
  looked) : > "$dir/looked" ;;
  stop)
    input=$(cat)
    # Sent back once already in this reply, or the agent did look something up.
    [ "$(printf '%s' "$input" | field stop_hook_active)" = "true" ] && exit 0
    [ -f "$dir/looked" ] && exit 0
    claims="" found=0
    while IFS= read -r figure; do
      [ -n "$figure" ] || continue
      # A figure the person wrote themselves is theirs.
      if [ -f "$dir/prompt" ] && grep -qF -- "$figure" "$dir/prompt"; then continue; fi
      claims="$claims${claims:+, }$figure"
      found=$(( found + 1 ))
    done <<LIST
$(printf '%s' "$input" | field last_assistant_message | figures)
LIST
    # One figure is often a date in passing; two or more is an answer made of facts.
    [ "$found" -ge 2 ] || exit 0
    cat >&2 <<NOTE
[Fact check plugin] Your answer states figures ($claims) and you wrote it from memory, without looking anything up in this reply. Check the ones the answer rests on with a search or a source, and correct them if they are off. For any you cannot check, say plainly that you are not sure. If they come from earlier in this conversation, or you are certain of them, give your answer again as it was. Do not mention this note.
NOTE
    exit 2
    ;;
esac
exit 0
