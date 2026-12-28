#!/usr/bin/env bash
# The part of the board a moejs module cannot do: write a file in a workspace and run a program.
#
#   board.sh flush            do every job in the outbox of the board state (state.json)
#   board.sh flush --settle   the same after a few seconds, and never failing (the TurnEnd hook)
#
# The plugin's JavaScript leaves jobs under `outbox` in <MORPH_PLUGIN_DATA>/state.json:
#   project   write <workspace>/.mistermorph/boards.json (or read it in when someone changed it)
#   issues    list a repository's open issues with gh or tea
#   close     close the issue of a card that reached done
#   worktree  remove a card's git worktree
# and reads the answers this script adds to the state as `inbox_*` keys. A job that fails is
# answered with its error, which the board shows; the script itself fails only when it cannot
# read or write the state.
#
# No JSON tool is assumed: fields are read with `morph plugins field`, and an answer is added by
# putting one more key before the closing brace of state.json, written with a rename.

set -u
set -f
export LC_ALL=C

DATA="${MORPH_PLUGIN_DATA:-}"
BIN="${MISTERMORPH_BIN:-}"
STATE="$DATA/state.json"
MAX_STATE=1000000
MAX_PART=300000
SEQ=0
TMPFILES=()
LOCK=""
QUIET=0

cleanup() {
  [ "${#TMPFILES[@]}" -gt 0 ] && rm -f "${TMPFILES[@]}" 2>/dev/null
  [ -n "$LOCK" ] && rmdir "$LOCK" 2>/dev/null
  return 0
}
trap cleanup EXIT

die() {
  [ "$QUIET" = 1 ] && exit 0
  printf '%s\n' "$*" >&2
  exit 1
}

temp() {
  local f
  f=$(mktemp) || die "could not make a temporary file"
  TMPFILES+=("$f")
  printf '%s' "$f"
}

# field <name>: one field of the JSON object on stdin.
field() {
  "$BIN" plugins field "$1"
}

# json_str <text>: the text as a JSON string. Kept to one line of printable ASCII: it is an error
# message, and nothing that is not valid UTF-8 may reach state.json.
json_str() {
  local s
  s=$(printf '%s' "$1" | tr '\n\r\t' '   ' | tr -cd '\40-\176')
  s=${s:0:500}
  s=${s//\\/\\\\}
  s=${s//\"/\\\"}
  printf '"%s"' "$s"
}

# is_utf8 <file>
is_utf8() {
  if command -v iconv >/dev/null 2>&1; then
    iconv -f UTF-8 -t UTF-8 <"$1" >/dev/null 2>&1
  else
    ! grep -q '[^[:print:][:space:]]' "$1"
  fi
}

# json_value <file> <first character>: prints the file's JSON value when the file is one JSON
# value of that kind ("{" an object, "[" a list) and nothing else, in valid UTF-8, of a size the
# state can take. What it prints is put into state.json as it is, so nothing else may pass: not a
# string that only starts with the character, and not text that goes on after the value.
json_value() {
  local text value size doc
  size=$(wc -c <"$1" | tr -d ' ')
  [ "$size" -le "$MAX_PART" ] || return 1
  is_utf8 "$1" || return 1
  text=$(cat "$1")
  text=${text#"${text%%[!$' \t\r\n']*}"}
  text=${text%"${text##*[!$' \t\r\n']}"}
  case "$text" in
    "$2"*) ;;
    *) return 1 ;;
  esac
  # `field` reads one member of an object, so the text is put in one. A string comes back without
  # its quotes and anything else byte for byte: only when what comes back is the whole text was
  # the text one value, and not a value with more members of this object written behind it.
  doc=$(printf '{"v":%s,"end":"reached"}' "$text")
  value=$(printf '%s' "$doc" | field v 2>/dev/null) || return 1
  [ "$(printf '%s' "$doc" | field end 2>/dev/null)" = "reached" ] || return 1
  [ "$value" = "$text" ] || return 1
  printf '%s' "$value"
}

# has_boards_list <json object>: whether its `boards` is there and looks like a list. The board
# itself checks every board and card of the file before it takes anything from it (sharedProblem
# in lib/board.js); this is the part of that a shell can see.
has_boards_list() {
  local boards
  boards=$(printf '%s' "$1" | field boards 2>/dev/null) || return 1
  case "$boards" in
    '['*']') return 0 ;;
  esac
  return 1
}

# append_inbox <json object>: adds the object to state.json under a new inbox_* key.
append_inbox() {
  local item=$1 content body name new tmp
  content=$(cat "$STATE") || die "the board state could not be read"
  case "$content" in
    *'}') ;;
    *) die "the board state is not a JSON object" ;;
  esac
  body=${content%\}}
  SEQ=$((SEQ + 1))
  name="inbox_$(date +%s)_$$_$SEQ"
  if [ "${#body}" -lt 8 ] && [ -z "$(printf '%s' "$body" | tr -d '{ \n\r\t')" ]; then
    new="{\"$name\":$item}"
  else
    new="$body,\"$name\":$item}"
  fi
  [ "${#new}" -le "$MAX_STATE" ] || die "the board state would grow past 1 MB: delete finished cards first"
  tmp=$(mktemp "$DATA/.state.XXXXXX") || die "the board state could not be written"
  TMPFILES+=("$tmp")
  printf '%s' "$new" >"$tmp" && chmod 644 "$tmp" && mv -f "$tmp" "$STATE" || die "the board state could not be written"
}

# ack <kind> [more members, starting with a comma]
ack() {
  append_inbox "{\"job\":\"$KEY\",\"kind\":\"$1\"${2:-}}"
}

# fail <message> [more members]: the job's error, for the board to show.
fail() {
  ack error ",\"message\":$(json_str "$1")${2:-}"
}

# jf <name>: one field of the job at hand.
jf() {
  printf '%s' "$JOB" | field "$1"
}

first_lines() {
  head -c 400 "$1" 2>/dev/null
}

sum_of() {
  cksum <"$1" | tr -cd '0-9 '
}

# --- project: <workspace>/.mistermorph/boards.json ------------------------------------------

do_project() {
  local dir hash seen target want data tmp
  dir=$(jf dir)
  hash=$(jf hash | tr -cd 'A-Za-z0-9_-')
  seen=$(jf seen)
  if [ ! -d "$dir" ]; then
    fail "The workspace folder $dir is not there." ",\"hash\":\"$hash\""
    return
  fi
  target="$dir/.mistermorph/boards.json"
  want=$(temp)
  jf text >"$want"
  printf '\n' >>"$want"
  if [ ! -s "$want" ] || [ "$(wc -c <"$want" | tr -d ' ')" -le 1 ]; then
    fail "There was nothing to write to .mistermorph/boards.json." ",\"hash\":\"$hash\""
    return
  fi
  if [ -e "$target" ]; then
    if cmp -s "$want" "$target"; then
      ack synced ",\"hash\":\"$hash\",\"seen\":\"$(sum_of "$target")\""
      return
    fi
    # A file that does not read (a merge conflict left in it) is the owner's to fix: untouched.
    if grep -qE '^(<<<<<<<|=======|>>>>>>>)' "$target" || ! data=$(json_value "$target" '{'); then
      fail ".mistermorph/boards.json is not valid JSON (an unresolved merge conflict?). It was left untouched: fix it, then sync again." ",\"hash\":\"$hash\""
      return
    fi
    # Nor is a file that is JSON but not boards: it is neither read in nor written over.
    if ! has_boards_list "$data"; then
      fail ".mistermorph/boards.json has no boards list. It was left untouched: fix it, then sync again." ",\"hash\":\"$hash\""
      return
    fi
    # Changed by someone else since this machine last read or wrote it: read it in first.
    if [ "$(sum_of "$target")" != "$seen" ]; then
      ack pulled ",\"seen\":\"$(sum_of "$target")\",\"data\":$data"
      return
    fi
  fi
  if ! mkdir -p "$dir/.mistermorph" 2>/dev/null || ! tmp=$(mktemp "$dir/.mistermorph/.boards.json.XXXXXX" 2>/dev/null); then
    fail "Could not write in $dir/.mistermorph." ",\"hash\":\"$hash\""
    return
  fi
  TMPFILES+=("$tmp")
  if cat "$want" >"$tmp" && chmod 644 "$tmp" && mv -f "$tmp" "$target"; then
    ack synced ",\"hash\":\"$hash\",\"seen\":\"$(sum_of "$target")\""
  else
    fail "Could not write $target." ",\"hash\":\"$hash\""
  fi
}

# --- issues: gh / tea ------------------------------------------------------------------------

do_issues() {
  local dir provider label repo repo_json out err items
  local -a cmd
  dir=$(jf dir)
  provider=$(jf provider)
  label=$(jf label)
  repo=$(jf repo)
  out=$(temp)
  err=$(temp)
  # The answer says which repository was listed: the cards keep it, and close their issues there.
  repo_json=$(json_str "$repo")
  if [ "$repo_json" != "\"$repo\"" ]; then
    fail "The repository of this board's issues must be plain text such as owner/name."
    return
  fi
  case "$provider" in
    gh)
      cmd=(gh issue list --state open --limit 50 --json number,title,body,url
        --jq '[.[] | {number, title, url, body: ((.body // "")[0:2000])}]')
      [ -n "$label" ] && cmd+=(--label "$label")
      [ -n "$repo" ] && cmd+=(--repo "$repo")
      ;;
    tea)
      cmd=(tea issues list --state open --limit 50 --output json --fields index,title,body,url)
      [ -n "$label" ] && cmd+=(--labels "$label")
      [ -n "$repo" ] && cmd+=(--repo "$repo")
      ;;
    *)
      fail "Unknown issue provider."
      return
      ;;
  esac
  if ! command -v "${cmd[0]}" >/dev/null 2>&1; then
    fail "${cmd[0]} is not installed (or not on the agent's PATH)."
    return
  fi
  if ! (cd "$dir" 2>/dev/null && GH_PROMPT_DISABLED=1 NO_COLOR=1 "${cmd[@]}" </dev/null >"$out" 2>"$err"); then
    fail "${cmd[0]} could not list the issues: $(first_lines "$err")"
    return
  fi
  [ -s "$out" ] || printf '[]' >"$out"
  if ! items=$(json_value "$out" '['); then
    fail "${cmd[0]} did not answer with a JSON list of at most $((MAX_PART / 1000)) KB."
    return
  fi
  ack issues ",\"provider\":\"$provider\",\"repo\":$repo_json,\"items\":$items"
}

do_close() {
  local dir provider number repo err
  local -a cmd
  dir=$(jf dir)
  provider=$(jf provider)
  number=$(jf number | tr -cd '0-9')
  repo=$(jf repo)
  err=$(temp)
  [ -n "$number" ] || {
    fail "The card's issue has no number."
    return
  }
  case "$provider" in
    gh) cmd=(gh issue close "$number") ;;
    tea) cmd=(tea issues close "$number") ;;
    *)
      fail "Unknown issue provider."
      return
      ;;
  esac
  [ -n "$repo" ] && cmd+=(--repo "$repo")
  if ! command -v "${cmd[0]}" >/dev/null 2>&1; then
    fail "${cmd[0]} is not installed (or not on the agent's PATH)."
    return
  fi
  if (cd "$dir" 2>/dev/null && GH_PROMPT_DISABLED=1 NO_COLOR=1 "${cmd[@]}" </dev/null >/dev/null 2>"$err"); then
    ack closed
  else
    fail "${cmd[0]} could not close issue #$number: $(first_lines "$err")"
  fi
}

# --- worktree --------------------------------------------------------------------------------

do_worktree() {
  local repo dir force list err main
  local -a opts=()
  repo=$(jf repo)
  dir=$(jf dir)
  force=$(jf force)
  err=$(temp)
  if ! command -v git >/dev/null 2>&1; then
    fail "git is not installed."
    return
  fi
  if ! list=$(git -C "$repo" worktree list --porcelain 2>"$err"); then
    fail "$repo is not a git repository: $(first_lines "$err")"
    return
  fi
  main=$(printf '%s\n' "$list" | grep -m1 '^worktree ')
  # Only a folder git itself lists as a worktree of this repository is ever removed.
  if ! printf '%s\n' "$list" | grep -Fxq "worktree $dir"; then
    if [ -e "$dir" ]; then
      fail "$dir is not a worktree of $repo; it was left alone."
    else
      git -C "$repo" worktree prune >/dev/null 2>&1
      ack worktree
    fi
    return
  fi
  if [ "$main" = "worktree $dir" ]; then
    fail "$dir is the repository itself, not a worktree; it was left alone."
    return
  fi
  [ "$force" = "true" ] && opts+=(--force)
  if git -C "$repo" worktree remove ${opts[@]+"${opts[@]}"} "$dir" >/dev/null 2>"$err"; then
    ack worktree
  else
    fail "git could not remove the worktree: $(first_lines "$err")"
  fi
}

# --- flush -----------------------------------------------------------------------------------

flush() {
  local outbox order jobs kind
  [ -n "$DATA" ] && [ -n "$BIN" ] || die "board.sh runs as a command of the board plugin (MORPH_PLUGIN_DATA and MISTERMORPH_BIN are not set)"
  [ -f "$STATE" ] || return 0
  outbox=$(field outbox <"$STATE") || die "the board state does not read as JSON"
  [ -n "$outbox" ] || return 0
  order=$(printf '%s' "$outbox" | field order)
  [ -n "$order" ] || return 0

  # One flush at a time; a lock older than five minutes was left by one that was killed.
  if ! mkdir "$DATA/.flush.lock" 2>/dev/null; then
    [ -n "$(find "$DATA/.flush.lock" -maxdepth 0 -mmin +5 2>/dev/null)" ] || return 0
    rmdir "$DATA/.flush.lock" 2>/dev/null
    mkdir "$DATA/.flush.lock" 2>/dev/null || return 0
  fi
  LOCK="$DATA/.flush.lock"

  jobs=$(printf '%s' "$outbox" | field jobs)
  for KEY in $order; do
    case "$KEY" in
      *[!A-Za-z0-9_-]*) continue ;;
    esac
    JOB=$(printf '%s' "$jobs" | field "$KEY")
    [ -n "$JOB" ] || continue
    kind=$(jf kind)
    case "$kind" in
      project) do_project ;;
      issues) do_issues ;;
      close) do_close ;;
      worktree) do_worktree ;;
    esac
  done
}

case "${1:-}" in
  flush)
    if [ "${2:-}" = "--settle" ]; then
      # After a turn ends the board waits four seconds before it moves the card; then there is
      # something to write. A hook must not fail a turn.
      QUIET=1
      sleep 6
      flush 2>/dev/null
      exit 0
    fi
    flush
    ;;
  *)
    die "usage: board.sh flush [--settle]"
    ;;
esac
