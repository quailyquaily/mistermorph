#!/usr/bin/env bash
# Achievements: counts what happens in conversations and unlocks badges.
#
#   achievements.sh message   a message arrived (UserPromptSubmit): count it, and print a note
#                             for the agent about each badge that was unlocked
#   achievements.sh lookup    the agent searched or read the web (PostToolUse)
#   achievements.sh file      the agent wrote a file (PostToolUse)
#   achievements.sh show      print the badges that were earned, for the skill
#   achievements.sh state     print the badges as JSON, as the plugin's page shows them
#
# Everything is kept in the plugin's data folder as plain text: one line per event, so two
# conversations at once cannot lose a count. state.json there is what the plugin's page shows
# (canvas/index.html); it is written again after each event.
#
#   messages.log   <day> TAB <conversation> TAB <hour, 0 to 23> TAB <length in characters>
#                  Lines written before 1.2.0 have only the day and the conversation. Such a line
#                  counts as a message of its day and its conversation; its hour and its length
#                  are not known, and it earns no badge that goes by either. The length is also
#                  left empty when the message could not be read.
#   lookups.log    <day>
#   files.log      <day>
#   unlocked.tsv   <badge id> TAB <day it was earned>
#   announce.log   the badges a lookup or a file unlocked, until the next message tells the agent
#
# A badge not yet earned is a secret: `state` gives its id and how far it is, never its name or
# how it is earned, and `show` only says how many there are.
set -u

case "${1:-}" in
  message | lookup | file)
    [ "${MISTERMORPH_RUN_SOURCE:-chat}" = "chat" ] || exit 0
    ;;
esac

data="${MORPH_PLUGIN_DATA:-${ACHIEVEMENTS_DATA:-}}"
[ -n "$data" ] || exit 0
mkdir -p "$data" || exit 0

# The badges: id | name | how it is earned | target (0: earned by one moment, with nothing to
# count). The page has the same ids in its own table, with each one's outline, colour and picture.
badges() {
  cat <<'LIST'
first-words|First words|your first message|1
warming-up|Warming up|10 messages|10
century|Century|100 messages|100
foothill|Foothill|500 messages|500
peak|Peak|1,000 messages|1000
range|Range|5,000 messages|5000
summit|Summit|10,000 messages|10000
three-in-a-row|Three in a row|a message on three days running|3
full-week|A full week|a message on seven days running|7
fortnight|Fortnight|a message on 14 days running|14
full-month|A full month|a message on 30 days running|30
hundred-days|Hundred days|a message on 100 days running|100
full-year|A full year|a message on 365 days running|365
thirty-days|Thirty days|30 days with a message|30
day-hundred|Day one hundred|100 days with a message|100
regular|Regular|10 conversations|10
familiar-face|Familiar face|50 conversations|50
old-friends|Old friends|100 conversations|100
inseparable|Inseparable|500 conversations|500
deep-dive|Deep dive|20 messages in one conversation|20
marathon|Marathon|50 messages in one conversation|50
odyssey|Odyssey|100 messages in one conversation|100
night-owl|Night owl|a message between 2 and 5 in the morning|0
early-bird|Early bird|a message between 5 and 7 in the morning|0
lunch-break|Lunch break|a message between 12 and 1 in the afternoon|0
witching-hour|Witching hour|a message in the hour after midnight|0
round-the-clock|Round the clock|a message in each of the day's 24 hours|24
dawn-to-dusk|Dawn to dusk|a message before 7 in the morning and one after 10 at night, on one day|0
night-shift|Night shift|a message between 2 and 5 in the morning, on five nights|5
dawn-patrol|Dawn patrol|a message between 5 and 7 in the morning, on five mornings|5
weekender|Weekender|a message on the Saturday and the Sunday of one weekend|2
weekday-warrior|Weekday warrior|a message on every day from Monday to Friday of one week|5
new-year|New year|a message on the first of January|0
leap-day|Leap day|a message on the 29th of February|0
friday-13|Friday the 13th|a message on a Friday the 13th|0
years-end|Year's end|a message on the 31st of December|0
anniversary|Anniversary|a message a year after your first|0
one-month-in|One month in|a message 30 days after your first|0
half-a-year|Half a year|a message 180 days after your first|0
storyteller|Storyteller|a message of more than 1,000 characters|0
novelist|Novelist|a message of more than 5,000 characters|0
short-and-sweet|Short and sweet|a message of five characters or fewer|0
busy-day|Busy day|20 messages in one day|20
on-fire|On fire|50 messages in one day|50
whirlwind|Whirlwind|100 messages in one day|100
juggler|Juggler|three conversations in one day|3
plate-spinner|Plate spinner|five conversations in one day|5
explorer|Explorer|the first time your agent looked something up on the web|1
bookworm|Bookworm|50 lookups on the web|50
scholar|Scholar|250 lookups on the web|250
librarian|Librarian|1,000 lookups on the web|1000
rabbit-hole|Rabbit hole|10 lookups on the web in one day|10
maker|Maker|the first file your agent wrote for you|1
workshop|Workshop|10 files written for you|10
factory|Factory|50 files written for you|50
gearworks|Gearworks|250 files written for you|250
productive-day|Productive day|five files written for you in one day|5
all-rounder|All-rounder|a message, a lookup and a file on one day|0
welcome-back|Welcome back|a message after a week away|0
long-time-no-see|Long time no see|a message after a month away|0
hat-trick|Hat trick|three badges on one day|3
collector|Collector|16 badges|16
halfway|Halfway|32 badges|32
completionist|Completionist|every other badge|63
LIST
}

# What `tally` sets, all of them whole numbers:
#   messages lookups files   how many of each there were
#   conversations best       conversations, and the most messages one of them had
#   days                     days with a message
#   streak run               days running up to today (0 once a day was missed), and the longest
#                            the days ever ran
#   day_messages day_conversations day_lookups day_files   the most in one day
#   nights dawns             days with a message between 2 and 5, and between 5 and 7
#   hours                    how many of the day's 24 hours had a message
#   lunch witching dusk      1: a message between 12 and 1; in the hour after midnight; before 7
#                            and after 10 at night on one day
#   weekend week             the most days of one weekend, and of one week's Monday to Friday
#   newyear leap fri13 yearend   1: a message on that date
#   since anniversary        days from the first message's day to the last one's; 1: a message a
#                            year or more after the first
#   long short               the longest message; 1: a message of one to five characters
#   allround                 1: a message, a lookup and a file on one day
#   away                     the most days between a day with a message and the one before it
#   had hat                  badges earned, "Completionist" not counted; the most on one day
tally() {
  messages=0 lookups=0 files=0 conversations=0 best=0 days=0 streak=0 run=0
  day_messages=0 day_conversations=0 day_lookups=0 day_files=0 nights=0 dawns=0 hours=0
  lunch=0 witching=0 dusk=0 weekend=0 week=0 newyear=0 leap=0 fri13=0 yearend=0
  since=0 anniversary=0 long=0 short=0 allround=0 away=0 had=0 hat=0
  set -- "today=$(date +%F)"
  [ -f "$data/messages.log" ] && set -- "$@" kind=m "$data/messages.log"
  [ -f "$data/lookups.log" ] && set -- "$@" kind=l "$data/lookups.log"
  [ -f "$data/files.log" ] && set -- "$@" kind=f "$data/files.log"
  [ -f "$data/unlocked.tsv" ] && set -- "$@" kind=u "$data/unlocked.tsv"
  # The days running come from the log. The file an earlier version kept them in is only read
  # when the log is not there.
  if [ ! -s "$data/messages.log" ] && [ -f "$data/streak" ]; then
    last="" kept=0
    read -r last kept < "$data/streak"
    case "$kept" in '' | *[!0-9]*) kept=0 ;; esac
    set -- "$@" "old_day=$last" "old_streak=$kept"
  fi
  eval "$(awk -F '\t' '
    # Days since 1970-01-01, for a day of the calendar.
    function daynum(y, m, d,    era, yoe, doy) {
      if (m <= 2) y -= 1
      era = int((y >= 0 ? y : y - 399) / 400)
      yoe = y - era * 400
      doy = int((153 * (m + (m > 2 ? -3 : 9)) + 2) / 5) + d - 1
      return era * 146097 + yoe * 365 + int(yoe / 4) - int(yoe / 100) + doy - 719468
    }
    # The day number of "2026-12-10", or -1 for anything else.
    function parse(text,    y, m, d) {
      if (text !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]$/) return -1
      y = substr(text, 1, 4) + 0; m = substr(text, 6, 2) + 0; d = substr(text, 9, 2) + 0
      if (m < 1 || m > 12 || d < 1 || d > 31) return -1
      return daynum(y, m, d)
    }
    function top(now, was) { return now > was ? now : was }
    kind == "m" {
      messages++
      if (++per_conversation[$2] == 1) conversations++
      best = top(per_conversation[$2], best)
      n = parse($1)
      if (n < 0) next
      if (!(n in on)) { on[n] = 1; days++; if (first == "" || n < first) { first = n; first_day = $1 } if (n > latest) latest = n }
      if ($1 > latest_day) latest_day = $1
      message_day[$1] = 1
      day_messages = top(++per_day[$1], day_messages)
      if (!(($1, $2) in met)) { met[$1, $2] = 1; day_conversations = top(++conversations_on[$1], day_conversations) }
      md = substr($1, 6)
      if (md == "01-01") newyear = 1
      if (md == "02-29") leap = 1
      if (md == "12-31") yearend = 1
      if (substr($1, 9) == "13" && (n + 4) % 7 == 5) fri13 = 1
      if ($3 ~ /^[0-9][0-9]?$/ && $3 + 0 < 24) {
        h = $3 + 0
        if (!(h in hour_seen)) { hour_seen[h] = 1; hours++ }
        if (h >= 2 && h < 5 && !($1 in night)) { night[$1] = 1; nights++ }
        if (h >= 5 && h < 7 && !($1 in dawn)) { dawn[$1] = 1; dawns++ }
        if (h == 12) lunch = 1
        if (h == 0) witching = 1
        if (h < 7) before[$1] = 1
        if (h >= 22) after[$1] = 1
        if (($1 in before) && ($1 in after)) dusk = 1
      }
      if ($4 ~ /^[0-9]+$/) {
        long = top($4 + 0, long)
        if ($4 + 0 >= 1 && $4 + 0 <= 5) short = 1
      }
      next
    }
    kind == "l" { lookups++; day_lookups = top(++lookups_on[$1], day_lookups); next }
    kind == "f" { files++; day_files = top(++files_on[$1], day_files); next }
    kind == "u" {
      if ($1 == "" || ($1 in got)) next
      got[$1] = 1
      if ($1 != "completionist") had++
      hat = top(++earned_on[$2], hat)
      next
    }
    END {
      now = parse(today)
      # The days in order: how long they ran, how long they stopped, and each week.
      if (days > 0) {
        length_now = 0
        for (n = first; n <= latest; n++) {
          if (!(n in on)) { length_now = 0; continue }
          length_now++
          run = top(length_now, run)
          if (before_n != "") away = top(n - before_n, away)
          before_n = n
          weekday = (n + 3) % 7   # 0 is Monday
          if (weekday < 5) week = top(++in_week[n - weekday], week)
          else weekend = top(++in_weekend[n - weekday], weekend)
        }
        since = latest - first
        year_on = sprintf("%04d%s", substr(first_day, 1, 4) + 1, substr(first_day, 5))
        if (latest_day >= year_on) anniversary = 1
        if (now >= 0) {
          n = (now in on) ? now : now - 1
          while (n in on) { streak++; n-- }
        }
        for (day in message_day) if ((day in lookups_on) && (day in files_on)) allround = 1
      } else if (old_streak + 0 > 0 && now >= 0) {
        n = parse(old_day)
        if (n == now || n == now - 1) streak = run = old_streak + 0
      }
      printf "messages=%d lookups=%d files=%d conversations=%d best=%d days=%d streak=%d run=%d\n", messages, lookups, files, conversations, best, days, streak, run
      printf "day_messages=%d day_conversations=%d day_lookups=%d day_files=%d nights=%d dawns=%d hours=%d\n", day_messages, day_conversations, day_lookups, day_files, nights, dawns, hours
      printf "lunch=%d witching=%d dusk=%d weekend=%d week=%d newyear=%d leap=%d fri13=%d yearend=%d\n", lunch, witching, dusk, weekend, week, newyear, leap, fri13, yearend
      printf "since=%d anniversary=%d long=%d short=%d allround=%d away=%d had=%d hat=%d\n", since, anniversary, long, short, allround, away, had, hat
    }
  ' "$@" /dev/null 2>/dev/null)"
}

# `progress <id>` sets how far a badge is (`have` of `target`). A badge earned by one moment has
# no target: `have` is then 1 once the moment has come.
progress() {
  target=0
  case "$1" in
    first-words) have=$messages target=1 ;;
    warming-up) have=$messages target=10 ;;
    century) have=$messages target=100 ;;
    foothill) have=$messages target=500 ;;
    peak) have=$messages target=1000 ;;
    range) have=$messages target=5000 ;;
    summit) have=$messages target=10000 ;;
    three-in-a-row) have=$run target=3 ;;
    full-week) have=$run target=7 ;;
    fortnight) have=$run target=14 ;;
    full-month) have=$run target=30 ;;
    hundred-days) have=$run target=100 ;;
    full-year) have=$run target=365 ;;
    thirty-days) have=$days target=30 ;;
    day-hundred) have=$days target=100 ;;
    regular) have=$conversations target=10 ;;
    familiar-face) have=$conversations target=50 ;;
    old-friends) have=$conversations target=100 ;;
    inseparable) have=$conversations target=500 ;;
    deep-dive) have=$best target=20 ;;
    marathon) have=$best target=50 ;;
    odyssey) have=$best target=100 ;;
    night-owl) have=$(( nights > 0 )) ;;
    early-bird) have=$(( dawns > 0 )) ;;
    lunch-break) have=$lunch ;;
    witching-hour) have=$witching ;;
    round-the-clock) have=$hours target=24 ;;
    dawn-to-dusk) have=$dusk ;;
    night-shift) have=$nights target=5 ;;
    dawn-patrol) have=$dawns target=5 ;;
    weekender) have=$weekend target=2 ;;
    weekday-warrior) have=$week target=5 ;;
    new-year) have=$newyear ;;
    leap-day) have=$leap ;;
    friday-13) have=$fri13 ;;
    years-end) have=$yearend ;;
    anniversary) have=$anniversary ;;
    one-month-in) have=$(( since >= 30 )) ;;
    half-a-year) have=$(( since >= 180 )) ;;
    storyteller) have=$(( long > 1000 )) ;;
    novelist) have=$(( long > 5000 )) ;;
    short-and-sweet) have=$short ;;
    busy-day) have=$day_messages target=20 ;;
    on-fire) have=$day_messages target=50 ;;
    whirlwind) have=$day_messages target=100 ;;
    juggler) have=$day_conversations target=3 ;;
    plate-spinner) have=$day_conversations target=5 ;;
    explorer) have=$lookups target=1 ;;
    bookworm) have=$lookups target=50 ;;
    scholar) have=$lookups target=250 ;;
    librarian) have=$lookups target=1000 ;;
    rabbit-hole) have=$day_lookups target=10 ;;
    maker) have=$files target=1 ;;
    workshop) have=$files target=10 ;;
    factory) have=$files target=50 ;;
    gearworks) have=$files target=250 ;;
    productive-day) have=$day_files target=5 ;;
    all-rounder) have=$allround ;;
    welcome-back) have=$(( away >= 7 )) ;;
    long-time-no-see) have=$(( away >= 30 )) ;;
    hat-trick) have=$hat target=3 ;;
    collector) have=$had target=16 ;;
    halfway) have=$had target=32 ;;
    completionist) have=$had target=63 ;;
    *) have=0 ;;
  esac
}

# `earned <id>` says whether a badge's condition holds now.
earned() {
  progress "$1"
  if [ "$target" -gt 0 ]; then [ "$have" -ge "$target" ]; else [ "$have" -ge 1 ]; fi
}

unlocked() { [ -f "$data/unlocked.tsv" ] && grep -q "^$1	" "$data/unlocked.tsv"; }

# Unlocks every badge whose condition holds now, and sets `new` to a line for each. A badge that
# is unlocked can earn another one (three on one day, 16 in all), so the list is gone through
# until nothing more comes of it.
unlock() {
  today=$(date +%F)
  new=""
  while :; do
    tally
    more=""
    while IFS='|' read -r id name how _; do
      if ! unlocked "$id" && earned "$id"; then
        printf '%s\t%s\n' "$id" "$today" >> "$data/unlocked.tsv"
        more="$more
- \"$name\": $how"
      fi
    done <<LIST
$(badges)
LIST
    [ -n "$more" ] || break
    new="$new$more"
  done
}

# The badges as JSON, in the list's order. One that was earned has its name and how it was
# earned; one that was not has neither. Names and descriptions are the list's own: they hold no
# quote or backslash.
state() {
  tally
  printf '{"badges":['
  sep=""
  while IFS='|' read -r id name how _; do
    progress "$id"
    [ "$have" -le "$target" ] || have=$target
    if unlocked "$id"; then
      when=$(grep "^$id	" "$data/unlocked.tsv" | head -1 | cut -f2)
      printf '%s\n{"id":"%s","name":"%s","how":"%s","earned":"%s","count":%s,"target":%s}' "$sep" "$id" "$name" "$how" "$when" "$target" "$target"
    else
      printf '%s\n{"id":"%s","earned":"","count":%s,"target":%s}' "$sep" "$id" "$have" "$target"
    fi
    sep=","
  done <<LIST
$(badges)
LIST
  printf '\n],"totals":{"messages":%s,"lookups":%s,"files":%s,"streak":%s}}\n' "$messages" "$lookups" "$files" "$streak"
}

# Writes state.json whole: the page never reads half of one.
write_state() {
  state > "$data/.state.$$" 2>/dev/null && mv -f "$data/.state.$$" "$data/state.json" || rm -f "$data/.state.$$"
}

# A lookup or a file: nobody reads what these hooks print, so what they unlock is kept for the
# next message to tell.
event() {
  date +%F >> "$data/$1"
  unlock
  [ -z "$new" ] || printf '%s\n' "${new#?}" >> "$data/announce.log"
  write_state
}

case "${1:-}" in
  lookup) event lookups.log ;;
  file) event files.log ;;
  state) state ;;

  message)
    session="${MISTERMORPH_SESSION_ID:-none}"
    hour=$(( 10#$(date +%H) ))
    # The message's length, when the program that runs the hook can read it out of the input.
    length=""
    if [ -n "${MISTERMORPH_BIN:-}" ]; then
      length=$("$MISTERMORPH_BIN" plugins field prompt 2>/dev/null | wc -m | tr -d ' '; exit "${PIPESTATUS[0]}") || length=""
    fi
    printf '%s\t%s\t%s\t%s\n' "$(date +%F)" "$session" "$hour" "$length" >> "$data/messages.log"

    unlock
    # What a lookup or a file unlocked since the last message is told now.
    if mv -f "$data/announce.log" "$data/.announce.$$" 2>/dev/null; then
      new="
$(cat "$data/.announce.$$")$new"
      rm -f "$data/.announce.$$"
    fi
    write_state
    if [ -n "$new" ] && [ "${MORPH_PLUGIN_CONFIG_ANNOUNCE:-true}" != "false" ]; then
      cat <<NOTE
[Achievements plugin] The person has just earned:$new
Tell them in one short line at the end of your reply, in your own voice. Say it once: do not bring it up again in later replies. They can ask for their achievements at any time.
NOTE
    fi
    ;;

  show)
    tally
    total=0 have=0 list=""
    while IFS='|' read -r id name how _; do
      total=$(( total + 1 ))
      if unlocked "$id"; then
        have=$(( have + 1 ))
        when=$(grep "^$id	" "$data/unlocked.tsv" | head -1 | cut -f2)
        list="$list
[x] $name: $how (earned $when)"
      fi
    done <<LIST
$(badges)
LIST
    echo "Achievements: $have of $total"
    [ -z "$list" ] || echo "$list"
    echo
    if [ "$have" -lt "$total" ]; then
      echo "$(( total - have )) more are not earned yet. What they are is a secret until they are earned."
      echo
    fi
    echo "So far: $messages messages, $lookups lookups on the web, $files files written, $streak days running."
    ;;
esac
exit 0
