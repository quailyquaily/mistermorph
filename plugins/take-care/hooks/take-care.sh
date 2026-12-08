#!/usr/bin/env bash
# Take care: with each message (UserPromptSubmit), tells the agent when it is very late or the
# person has been at it for hours. What the hook prints is a note the agent reads before the
# message; the agent decides whether and how to say something.
#
# The clock is the one of the machine the agent runs on. Set these in the environment to change
# the defaults:
#   TAKE_CARE_LATE_FROM   first hour that counts as late (default 1)
#   TAKE_CARE_LATE_UNTIL  first hour that no longer does (default 5)
#   TAKE_CARE_LONG_HOURS  hours at a stretch before a break is suggested (default 3)
set -u

data="${MORPH_PLUGIN_DATA:-}"
[ -n "$data" ] || exit 0
mkdir -p "$data" || exit 0

late_from=${TAKE_CARE_LATE_FROM:-1}
late_until=${TAKE_CARE_LATE_UNTIL:-5}
long_hours=${TAKE_CARE_LONG_HOURS:-3}
gap=$(( 45 * 60 )) # a pause this long ends a stretch

now=$(date +%s)
hour=$(( 10#$(date +%H) ))
today=$(date +%F)

# The stretch the person is in, across all conversations: when it began, when the last message
# came, and whether the break was suggested already.
start=$now last=0 told=0
[ -f "$data/stretch" ] && read -r start last told < "$data/stretch"
if [ $(( now - last )) -gt "$gap" ]; then
  start=$now told=0
fi

note=""
if [ "$hour" -ge "$late_from" ] && [ "$hour" -lt "$late_until" ] && [ "$(cat "$data/late" 2>/dev/null)" != "$today" ]; then
  # Once a night.
  echo "$today" > "$data/late"
  note="It is $(date +%H:%M) at night where you run, which is most likely the person's time too."
elif [ "$told" = 0 ] && [ $(( now - start )) -ge $(( long_hours * 3600 )) ]; then
  # Once a stretch.
  told=1
  note="The person has been talking with you for about $(( (now - start) / 3600 )) hours with no real pause."
fi
echo "$start $now $told" > "$data/stretch"

[ -n "$note" ] || exit 0
cat <<NOTE
[Take care plugin] $note
Answer what they asked first. Then, if it fits, add one kind line about resting or picking this up later, in your own voice. No lecture, and do not say it again in later replies. Leave it out if they are in the middle of something urgent.
NOTE
