#!/usr/bin/env bash
# Achievements: counts what happens in conversations and unlocks badges.
#
#   achievements.sh message   a message arrived (UserPromptSubmit): count it, and print a note
#                             for the agent about each badge it unlocked
#   achievements.sh lookup    the agent searched or read the web (PostToolUse)
#   achievements.sh file      the agent wrote a file (PostToolUse)
#   achievements.sh show      print the badges, for the skill
#
# Everything is kept in the plugin's data folder as plain text: one line per event, so two
# conversations at once cannot lose a count.
set -u

data="${MORPH_PLUGIN_DATA:-${ACHIEVEMENTS_DATA:-}}"
[ -n "$data" ] || exit 0
mkdir -p "$data" || exit 0

count() { [ -f "$data/$1" ] && wc -l < "$data/$1" | tr -d ' ' || echo 0; }
day_of() { date -d "@$1" +%F 2>/dev/null || date -r "$1" +%F; }

# The badges: id | name | how it is earned. `earned <id>` says whether its condition holds now.
badges() {
  cat <<'LIST'
first-words|First words|your first message
night-owl|Night owl|a message between 2 and 5 in the morning
early-bird|Early bird|a message between 5 and 7 in the morning
storyteller|Storyteller|a message of more than 1,000 characters
deep-dive|Deep dive|20 messages in one conversation
regular|Regular|10 conversations
three-in-a-row|Three in a row|a message on three days running
full-week|A full week|a message on seven days running
century|Century|100 messages
explorer|Explorer|the first time your agent looked something up on the web
bookworm|Bookworm|50 lookups on the web
maker|Maker|the first file your agent wrote for you
LIST
}

earned() {
  case "$1" in
    first-words) [ "$messages" -ge 1 ] ;;
    night-owl) [ "$hour" -ge 2 ] && [ "$hour" -lt 5 ] ;;
    early-bird) [ "$hour" -ge 5 ] && [ "$hour" -lt 7 ] ;;
    storyteller) [ "$length" -gt 1000 ] ;;
    deep-dive) [ "$here" -ge 20 ] ;;
    regular) [ "$conversations" -ge 10 ] ;;
    three-in-a-row) [ "$streak" -ge 3 ] ;;
    full-week) [ "$streak" -ge 7 ] ;;
    century) [ "$messages" -ge 100 ] ;;
    explorer) [ "$lookups" -ge 1 ] ;;
    bookworm) [ "$lookups" -ge 50 ] ;;
    maker) [ "$files" -ge 1 ] ;;
    *) false ;;
  esac
}

unlocked() { [ -f "$data/unlocked.tsv" ] && grep -q "^$1	" "$data/unlocked.tsv"; }

case "${1:-}" in
  lookup) echo "$(date +%F)" >> "$data/lookups.log" ;;
  file) echo "$(date +%F)" >> "$data/files.log" ;;

  message)
    today=$(date +%F)
    session="${MISTERMORPH_SESSION_ID:-none}"
    # The message's length, when the program that runs the hook can read it out of the input.
    length=0
    if [ -n "${MISTERMORPH_BIN:-}" ]; then
      length=$("$MISTERMORPH_BIN" plugins field prompt 2>/dev/null | wc -m | tr -d ' ')
    fi
    printf '%s\t%s\n' "$today" "$session" >> "$data/messages.log"

    # Days running: the last day a message came, and how many days in a row it has been.
    last="" streak=0
    [ -f "$data/streak" ] && read -r last streak < "$data/streak"
    if [ "$last" != "$today" ]; then
      if [ "$last" = "$(day_of $(( $(date +%s) - 86400 )))" ]; then
        streak=$(( streak + 1 ))
      else
        streak=1
      fi
      echo "$today $streak" > "$data/streak"
    fi

    messages=$(count messages.log)
    lookups=$(count lookups.log)
    files=$(count files.log)
    hour=$(( 10#$(date +%H) ))
    here=$(grep -c "	$session\$" "$data/messages.log")
    conversations=$(cut -f2 "$data/messages.log" | sort -u | wc -l | tr -d ' ')

    new=""
    while IFS='|' read -r id name how; do
      if ! unlocked "$id" && earned "$id"; then
        printf '%s\t%s\n' "$id" "$today" >> "$data/unlocked.tsv"
        new="$new
- \"$name\": $how"
      fi
    done <<LIST
$(badges)
LIST
    if [ -n "$new" ]; then
      cat <<NOTE
[Achievements plugin] The person has just earned:$new
Tell them in one short line at the end of your reply, in your own voice. Say it once: do not bring it up again in later replies. They can ask for their achievements at any time.
NOTE
    fi
    ;;

  show)
    total=$(badges | wc -l | tr -d ' ')
    have=$(count unlocked.tsv)
    echo "Achievements: $have of $total"
    echo
    while IFS='|' read -r id name how; do
      if unlocked "$id"; then
        when=$(grep "^$id	" "$data/unlocked.tsv" | head -1 | cut -f2)
        echo "[x] $name: $how (earned $when)"
      else
        echo "[ ] $name: $how"
      fi
    done <<LIST
$(badges)
LIST
    echo
    echo "So far: $(count messages.log) messages, $(count lookups.log) lookups on the web, $(count files.log) files written."
    ;;
esac
exit 0
