#!/usr/bin/env bash
# Achievements: counts what happens in conversations and unlocks badges.
#
#   achievements.sh message   a message arrived (UserPromptSubmit): count it, and print a note
#                             for the agent about each badge it unlocked
#   achievements.sh lookup    the agent searched or read the web (PostToolUse)
#   achievements.sh file      the agent wrote a file (PostToolUse)
#   achievements.sh show      print the badges, for the skill
#   achievements.sh state     print the badges as JSON, as the plugin's page shows them
#   achievements.sh goal      the page's set_goal action: mark the badge the person is going for
#                             (its id is in the JSON on standard input), or unmark it
#
# Everything is kept in the plugin's data folder as plain text: one line per event, so two
# conversations at once cannot lose a count. state.json there is what the plugin's page shows
# (canvas/index.html); it is written again after each event.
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

# The counts so far. `best` is the most messages one conversation had; `streak` the days running
# up to today, 0 once a day was missed.
tally() {
  messages=$(count messages.log)
  lookups=$(count lookups.log)
  files=$(count files.log)
  conversations=0 best=0
  if [ -f "$data/messages.log" ]; then
    conversations=$(cut -f2 "$data/messages.log" | sort -u | wc -l | tr -d ' ')
    best=$(cut -f2 "$data/messages.log" | sort | uniq -c | sort -rn | head -1 | awk '{print $1 + 0}')
  fi
  last="" streak=0
  [ -f "$data/streak" ] && read -r last streak < "$data/streak"
  now=$(date +%s)
  if [ "$last" != "$(day_of "$now")" ] && [ "$last" != "$(day_of $(( now - 86400 )))" ]; then
    streak=0
  fi
}

# `progress <id>` sets how far a badge is (`have` of `target`); a badge earned by one moment has
# no target.
progress() {
  case "$1" in
    first-words) have=$messages target=1 ;;
    deep-dive) have=$best target=20 ;;
    regular) have=$conversations target=10 ;;
    three-in-a-row) have=$streak target=3 ;;
    full-week) have=$streak target=7 ;;
    century) have=$messages target=100 ;;
    explorer) have=$lookups target=1 ;;
    bookworm) have=$lookups target=50 ;;
    maker) have=$files target=1 ;;
    *) have=0 target=0 ;;
  esac
  [ "$have" -le "$target" ] || have=$target
}

# The badges as JSON. Names and descriptions are the list's own: they hold no quote or backslash.
state() {
  tally
  printf '{"badges":['
  sep=""
  while IFS='|' read -r id name how; do
    when=""
    if unlocked "$id"; then
      when=$(grep "^$id	" "$data/unlocked.tsv" | head -1 | cut -f2)
    fi
    progress "$id"
    [ -z "$when" ] || have=$target
    printf '%s\n{"id":"%s","name":"%s","how":"%s","earned":"%s","count":%s,"target":%s}' "$sep" "$id" "$name" "$how" "$when" "$have" "$target"
    sep=","
  done <<LIST
$(badges)
LIST
  # The badge the person is going for, until it is earned.
  goal=""
  [ -f "$data/goal" ] && read -r goal < "$data/goal"
  if [ -n "$goal" ] && unlocked "$goal"; then goal=""; fi
  printf '\n],"goal":"%s","totals":{"messages":%s,"lookups":%s,"files":%s,"streak":%s}}\n' "$goal" "$messages" "$lookups" "$files" "$streak"
}

# Writes state.json whole: the page never reads half of one.
write_state() {
  state > "$data/.state.$$" 2>/dev/null && mv -f "$data/.state.$$" "$data/state.json" || rm -f "$data/.state.$$"
}

case "${1:-}" in
  lookup) echo "$(date +%F)" >> "$data/lookups.log"; write_state ;;
  file) echo "$(date +%F)" >> "$data/files.log"; write_state ;;
  state) state ;;

  goal)
    # The id was checked against the action's schema: lower-case letters, digits and hyphens.
    id=$(sed -n 's/.*"id"[[:space:]]*:[[:space:]]*"\([a-z0-9-]*\)".*/\1/p' | head -1)
    if [ -n "$id" ] && ! badges | grep -q "^$id|"; then
      echo "there is no badge \"$id\"" >&2
      exit 1
    fi
    current=""
    [ -f "$data/goal" ] && read -r current < "$data/goal"
    # Choosing the same badge again, or none, unmarks it.
    if [ -z "$id" ] || [ "$id" = "$current" ]; then
      rm -f "$data/goal"
    else
      echo "$id" > "$data/goal"
    fi
    write_state
    ;;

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

    tally
    hour=$(( 10#$(date +%H) ))
    here=$(grep -c "	$session\$" "$data/messages.log")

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
    write_state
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
