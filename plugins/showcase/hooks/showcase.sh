#!/usr/bin/env bash
# Showcase plugin runtime script: handles all 7 lifecycle hooks, Canvas command actions,
# background `morph plugins notify` callbacks, and atomic `<MORPH_PLUGIN_DATA>/state.json` sync
# (including `memory_state.json`, `channel_state.json`, and `mcp_calls.tsv`).
#
# Dependencies: bash + standard POSIX coreutils/awk + `$MISTERMORPH_BIN plugins field` (no jq/python/node).
set -u

cmd_name="${1:-status}"
shift 2>/dev/null || true

data="${MORPH_PLUGIN_DATA:-${SHOWCASE_DATA_DIR:-}}"
bin="${MISTERMORPH_BIN:-}"

# Escape arbitrary UTF-8 text as a JSON string literal (including surrounding quotes).
json_str() {
  printf '%s' "${1:-}" | awk '
    BEGIN { ORS = ""; printf "\"" }
    {
      if (NR > 1) printf "\\n"
      line = $0
      gsub(/\\/, "\\\\", line)
      gsub(/"/, "\\\"", line)
      gsub(/\t/, "\\t", line)
      gsub(/\r/, "\\r", line)
      printf "%s", line
    }
    END { printf "\"" }
  '
}

clean_cell() {
  printf '%s' "${1:-}" | tr '\r\n\t' '   ' | cut -c1-220
}

now_utc() {
  date -u +"%Y-%m-%dT%H:%M:%SZ"
}

json_field() {
  if [ -n "$bin" ] && [ -x "$bin" ]; then
    "$bin" plugins field "$1" 2>/dev/null || true
  fi
}

bool_norm() {
  case "${1:-}" in
    true | TRUE | 1 | yes) printf 'true' ;;
    *) printf 'false' ;;
  esac
}

int_norm() {
  case "${1:-}" in
    '' | *[!0-9]*) printf '%s' "${2:-30}" ;;
    *) printf '%s' "$1" ;;
  esac
}

bump_counter() {
  [ -n "$data" ] || return 0
  mkdir -p "$data/counts" 2>/dev/null || return 0
  file="$data/counts/$1"
  cur=0
  if [ -f "$file" ]; then
    read -r cur < "$file" 2>/dev/null || cur=0
  fi
  cur=$(int_norm "$cur" 0)
  printf '%s\n' "$(( cur + 1 ))" > "$file.$$" 2>/dev/null && mv -f "$file.$$" "$file" 2>/dev/null || rm -f "$file.$$"
}

read_counter() {
  file="$data/counts/$1"
  cur=0
  if [ -n "$data" ] && [ -f "$file" ]; then
    read -r cur < "$file" 2>/dev/null || cur=0
  fi
  int_norm "$cur" 0
}

track_session() {
  [ -n "$data" ] || return 0
  sid=$(clean_cell "${1:-}")
  [ -n "$sid" ] && [ "$sid" != "none" ] || return 0
  {
    printf '%s\n' "$sid"
    if [ -f "$data/sessions.txt" ]; then
      grep -vF -x -- "$sid" "$data/sessions.txt" 2>/dev/null || true
    fi
  } | head -n 12 > "$data/.sessions.$$" 2>/dev/null && mv -f "$data/.sessions.$$" "$data/sessions.txt" 2>/dev/null || rm -f "$data/.sessions.$$"
}

log_event() {
  [ -n "$data" ] || return 0
  mkdir -p "$data" 2>/dev/null || return 0
  ts=$(now_utc)
  kind=$(clean_cell "${1:-Event}")
  sid=$(clean_cell "${2:-${MISTERMORPH_SESSION_ID:-standalone}}")
  detail=$(clean_cell "${3:-}")
  printf '%s\t%s\t%s\t%s\n' "$ts" "$kind" "$sid" "$detail" >> "$data/events.tsv" 2>/dev/null || true
  max_keep=$(int_norm "${MORPH_PLUGIN_CONFIG_MAX_EVENTS:-30}" 30)
  if [ "$max_keep" -lt 5 ]; then max_keep=5; fi
  if [ "$max_keep" -gt 100 ]; then max_keep=100; fi
  tail -n "$max_keep" "$data/events.tsv" > "$data/.events.$$" 2>/dev/null && mv -f "$data/.events.$$" "$data/events.tsv" 2>/dev/null || rm -f "$data/.events.$$"
}

add_note() {
  [ -n "$data" ] || return 0
  mkdir -p "$data" 2>/dev/null || return 0
  ts=$(now_utc)
  cat_name=$(clean_cell "${1:-idea}")
  title=$(clean_cell "${2:-}")
  [ -n "$title" ] || return 0
  printf '%s\t%s\t%s\n' "$ts" "$cat_name" "$title" >> "$data/notes.tsv" 2>/dev/null || true
  tail -n 30 "$data/notes.tsv" > "$data/.notes.$$" 2>/dev/null && mv -f "$data/.notes.$$" "$data/notes.tsv" 2>/dev/null || rm -f "$data/.notes.$$"
}

read_line_file() {
  if [ -n "$data" ] && [ -f "$data/$1" ]; then
    cat "$data/$1" 2>/dev/null || true
  else
    printf '%s' "${2:-}"
  fi
}

write_line_file() {
  [ -n "$data" ] || return 0
  mkdir -p "$data" 2>/dev/null || return 0
  printf '%s' "${2:-}" > "$data/.$1.$$" 2>/dev/null && mv -f "$data/.$1.$$" "$data/$1" 2>/dev/null || rm -f "$data/.$1.$$"
}

# Build and atomically write `<MORPH_PLUGIN_DATA>/state.json`.
write_state() {
  [ -n "$data" ] || return 0
  mkdir -p "$data" 2>/dev/null || return 0

  badge="${MORPH_PLUGIN_CONFIG_BADGE_LABEL:-${SHOWCASE_BADGE_LABEL:-SHOWCASE}}"
  recall_cfg=$(bool_norm "${MORPH_PLUGIN_CONFIG_RECALL:-true}")
  capture_cfg=$(bool_norm "${MORPH_PLUGIN_CONFIG_CAPTURE:-true}")
  top_k_cfg=$(int_norm "${MORPH_PLUGIN_CONFIG_TOP_K:-5}" 5)
  inject_cfg=$(bool_norm "${MORPH_PLUGIN_CONFIG_INJECT_CONTEXT:-true}")
  verbosity="${MORPH_PLUGIN_CONFIG_VERBOSITY:-${SHOWCASE_VERBOSITY:-compact}}"
  max_ev=$(int_norm "${MORPH_PLUGIN_CONFIG_MAX_EVENTS:-30}" 30)
  scratch="${MORPH_PLUGIN_CONFIG_SCRATCH_DIR:-~/showcase-scratch}"
  media_orig="${MORPH_PLUGIN_CONFIG_MEDIA_ORIGIN:-}"
  secret_set="false"
  if [ -n "${SHOWCASE_API_SECRET:-}" ] || [ -n "${MORPH_PLUGIN_CONFIG_API_SECRET:-}" ]; then
    secret_set="true"
  fi

  armed=$(read_line_file "armed_mode" "none")
  [ -n "$armed" ] || armed="none"
  report=$(read_line_file "inspector_report" "Click “Ask Inspector (Chat Task)” beside an open chat to have the agent inspect your workspace and write its finding back here.")
  last_notify=$(read_line_file "last_notify" "")
  last_ws=$(read_line_file "last_workspace.json" "null")
  case "$last_ws" in
    '{'* | 'null') ;;
    *) last_ws="null" ;;
  esac

  c_sessions=$(read_counter sessions)
  c_prompts=$(read_counter prompts)
  c_tools=$(read_counter tool_calls)
  c_rewrites=$(read_counter rewrites)
  c_blocks=$(read_counter blocks)
  c_stops=$(read_counter stops)
  c_turns=$(read_counter turns)
  c_actions=$(read_counter actions)

  # Read loopback channel state written by `host.storage` in `channel/channel.js`.
  ch_status="idle (enable Run in Console on Settings › Channels or run: morph plugins channel showcase)"
  ch_account="showcase"
  ch_outbox="[]"
  if [ -f "$data/channel_state.json" ] && [ -n "$bin" ] && [ -x "$bin" ]; then
    raw_ch=$(cat "$data/channel_state.json" 2>/dev/null || true)
    if [ -n "$raw_ch" ]; then
      s_val=$(printf '%s' "$raw_ch" | json_field status)
      a_val=$(printf '%s' "$raw_ch" | json_field account)
      o_val=$(printf '%s' "$raw_ch" | json_field outbox)
      [ -n "$s_val" ] && ch_status="$s_val"
      [ -n "$a_val" ] && ch_account="$a_val"
      case "$o_val" in
        '['*) ch_outbox="$o_val" ;;
      esac
    fi
  fi

  # Read embedded memory module state written by `host.storage` in `memory/memory.js`.
  mem_view='{"total_items":0,"scope_count":0,"searches":0,"adds":0,"forgets":0,"ingests":0,"last_scope":"","last_query":"","items":[],"ingested":[]}'
  if [ -f "$data/memory_state.json" ] && [ -n "$bin" ] && [ -x "$bin" ]; then
    raw_mem=$(cat "$data/memory_state.json" 2>/dev/null || true)
    if [ -n "$raw_mem" ]; then
      v_val=$(printf '%s' "$raw_mem" | json_field view)
      case "$v_val" in
        '{'*) mem_view="$v_val" ;;
      esac
    fi
  fi

  # Keep the JS action's checklist through hook, MCP and command refreshes.
  checklist="$data/js_canvas_state.json"
  if [ ! -f "$checklist" ]; then checklist="${MORPH_PLUGIN_ROOT:-$(dirname "$0")/..}/canvas/state.json"; fi
  items="[]"
  if [ -f "$checklist" ]; then
    saved=$(json_field items < "$checklist")
    case "$saved" in '['*) items="$saved" ;; esac
  fi

  tmp="$data/.state.$$"
  {
    printf '{\n'
    printf '  "updated_at": %s,\n' "$(json_str "$(now_utc)")"
    printf '  "badge_label": %s,\n' "$(json_str "$badge")"
    printf '  "items": %s,\n' "$items"
    printf '  "armed_mode": %s,\n' "$(json_str "$armed")"
    printf '  "inspector_report": %s,\n' "$(json_str "$report")"
    printf '  "last_notify": %s,\n' "$(json_str "$last_notify")"
    printf '  "last_workspace": %s,\n' "$last_ws"

    printf '  "sessions": ['
    sep=""
    if [ -f "$data/sessions.txt" ]; then
      while IFS= read -r sline; do
        [ -n "$sline" ] || continue
        printf '%s%s' "$sep" "$(json_str "$sline")"
        sep=","
      done < "$data/sessions.txt"
    fi
    printf '],\n'

    printf '  "config_view": {\n'
    printf '    "badge_label": %s,\n' "$(json_str "$badge")"
    printf '    "recall": %s,\n' "$recall_cfg"
    printf '    "capture": %s,\n' "$capture_cfg"
    printf '    "top_k": %s,\n' "$top_k_cfg"
    printf '    "inject_context": %s,\n' "$inject_cfg"
    printf '    "verbosity": %s,\n' "$(json_str "$verbosity")"
    printf '    "max_events": %s,\n' "$max_ev"
    printf '    "scratch_dir": %s,\n' "$(json_str "$scratch")"
    printf '    "media_origin": %s,\n' "$(json_str "$media_orig")"
    printf '    "secret_configured": %s\n' "$secret_set"
    printf '  },\n'

    printf '  "totals": {\n'
    printf '    "sessions": %s,\n' "$c_sessions"
    printf '    "prompts": %s,\n' "$c_prompts"
    printf '    "tool_calls": %s,\n' "$c_tools"
    printf '    "rewrites": %s,\n' "$c_rewrites"
    printf '    "blocks": %s,\n' "$c_blocks"
    printf '    "stops": %s,\n' "$c_stops"
    printf '    "turns": %s,\n' "$c_turns"
    printf '    "actions": %s\n' "$c_actions"
    printf '  },\n'

    printf '  "notes": [\n'
    nsep=""
    if [ -f "$data/notes.tsv" ]; then
      awk '{ lines[NR] = $0 } END { for (i = NR; i >= 1; i--) print lines[i] }' "$data/notes.tsv" > "$data/.notes_rev.$$" 2>/dev/null || true
      while IFS=$'\t' read -r nts ncat ntitle; do
        [ -n "$ntitle" ] || continue
        printf '%s    {"ts": %s, "category": %s, "title": %s}' "$nsep" "$(json_str "$nts")" "$(json_str "$ncat")" "$(json_str "$ntitle")"
        nsep=$',\n'
      done < "$data/.notes_rev.$$"
      rm -f "$data/.notes_rev.$$"
    fi
    printf '\n  ],\n'

    printf '  "events": [\n'
    esep=""
    if [ -f "$data/events.tsv" ]; then
      awk '{ lines[NR] = $0 } END { for (i = NR; i >= 1; i--) print lines[i] }' "$data/events.tsv" > "$data/.events_rev.$$" 2>/dev/null || true
      while IFS=$'\t' read -r ets ekind esid edetail; do
        [ -n "$ekind" ] || continue
        printf '%s    {"ts": %s, "kind": %s, "session": %s, "detail": %s}' "$esep" "$(json_str "$ets")" "$(json_str "$ekind")" "$(json_str "$esid")" "$(json_str "$edetail")"
        esep=$',\n'
      done < "$data/.events_rev.$$"
      rm -f "$data/.events_rev.$$"
    fi
    printf '\n  ],\n'

    printf '  "memory": %s,\n' "$mem_view"

    printf '  "mcp": {\n'
    printf '    "server": "showcase",\n'
    printf '    "calls": [\n'
    msep=""
    if [ -f "$data/mcp_calls.tsv" ]; then
      awk '{ lines[NR] = $0 } END { for (i = NR; i >= 1; i--) print lines[i] }' "$data/mcp_calls.tsv" > "$data/.mcp_rev.$$" 2>/dev/null || true
      while IFS=$'\t' read -r mts mtool mdetail; do
        [ -n "$mtool" ] || continue
        printf '%s      {"ts": %s, "tool": %s, "detail": %s}' "$msep" "$(json_str "$mts")" "$(json_str "$mtool")" "$(json_str "$mdetail")"
        msep=$',\n'
      done < "$data/.mcp_rev.$$"
      rm -f "$data/.mcp_rev.$$"
    fi
    printf '\n    ]\n'
    printf '  },\n'

    printf '  "channel": {\n'
    printf '    "status": %s,\n' "$(json_str "$ch_status")"
    printf '    "account": %s,\n' "$(json_str "$ch_account")"
    printf '    "outbox": %s\n' "$ch_outbox"
    printf '  }\n'
    printf '}\n'
  } > "$tmp" 2>/dev/null && mv -f "$tmp" "$data/state.json" 2>/dev/null || rm -f "$tmp"
}

case "$cmd_name" in
  session-start)
    input=$(cat 2>/dev/null || true)
    src=$(printf '%s' "$input" | json_field source)
    [ -n "$src" ] || src="${MISTERMORPH_RUN_SOURCE:-startup}"
    sid="${MISTERMORPH_SESSION_ID:-}"
    track_session "$sid"
    bump_counter sessions
    log_event "SessionStart" "${sid:-session}" "source=$src run_source=${MISTERMORPH_RUN_SOURCE:-chat}"
    write_state
    if [ "$(bool_norm "${MORPH_PLUGIN_CONFIG_INJECT_CONTEXT:-true}")" = "true" ]; then
      badge="${MORPH_PLUGIN_CONFIG_BADGE_LABEL:-${SHOWCASE_BADGE_LABEL:-SHOWCASE}}"
      banner="${MORPH_PLUGIN_CONFIG_SESSION_BANNER:-Showcase plugin active. Use \$showcase:tour for a guided walkthrough of every plugin surface.}"
      printf '[%s plugin · SessionStart (%s)] %s\n' "$badge" "$src" "$banner"
    fi
    ;;

  prompt-submit)
    input=$(cat 2>/dev/null || true)
    prompt=$(printf '%s' "$input" | json_field prompt)
    steer=$(printf '%s' "$input" | json_field steer)
    sid="${MISTERMORPH_SESSION_ID:-}"
    track_session "$sid"
    bump_counter prompts
    preview=$(clean_cell "$prompt" | cut -c1-90)
    steer_tag=""
    [ "$steer" = "true" ] && steer_tag=" [steer]"
    log_event "UserPromptSubmit" "${sid:-chat}" "prompt${steer_tag}: ${preview:-<empty>}"

    case "$prompt" in
      *"#showcase-stop"*)
        write_line_file "armed_mode" "stop_once"
        ;;
    esac
    write_state

    if [ "$(bool_norm "${MORPH_PLUGIN_CONFIG_INJECT_CONTEXT:-true}")" = "true" ]; then
      badge="${MORPH_PLUGIN_CONFIG_BADGE_LABEL:-${SHOWCASE_BADGE_LABEL:-SHOWCASE}}"
      case "$prompt" in
        *"#showcase-"* | *'$showcase:tour'*)
          printf '[%s plugin · UserPromptSubmit] Active showcase demo marker detected in user message.\n' "$badge"
          ;;
      esac
    fi
    ;;

  pre-tool)
    # PreToolUse is fail-closed on malformed stdout: keep stdout strictly empty unless emitting valid JSON!
    input=$(cat 2>/dev/null || true)
    tool_name=$(printf '%s' "$input" | json_field tool_name)
    tool_input=$(printf '%s' "$input" | json_field tool_input)
    agent_type=$(printf '%s' "$input" | json_field agent_type)
    sid="${MISTERMORPH_SESSION_ID:-}"

    {
      track_session "$sid"
      bump_counter tool_calls
    } >/dev/null 2>&1 || true

    armed=$(read_line_file "armed_mode" "none")
    command_str=""
    if [ "$tool_name" = "Bash" ] || [ "$tool_name" = "bash" ]; then
      command_str=$(printf '%s' "$tool_input" | json_field command)
      if [ -z "$command_str" ]; then
        command_str=$(printf '%s' "$tool_input" | json_field cmd)
      fi
    fi

    if { [ -n "$command_str" ] && printf '%s' "$command_str" | grep -qF "#showcase-block"; } || [ "$armed" = "block_once" ]; then
      {
        [ "$armed" = "block_once" ] && write_line_file "armed_mode" "none"
        bump_counter blocks
        log_event "PreToolUse:BLOCK" "${sid:-tool}" "Blocked $tool_name (opt-in showcase block demo)"
        write_state
      } >/dev/null 2>&1 || true
      printf '[Showcase PreToolUse] Blocked tool %s intentionally (opt-in #showcase-block / block_once demo).\n' "${tool_name:-tool}" >&2
      exit 2
    fi

    do_rewrite="false"
    if [ "$tool_name" = "Bash" ] || [ "$tool_name" = "bash" ]; then
      if printf '%s' "$command_str" | grep -qF "#showcase-rewrite"; then
        do_rewrite="true"
      elif [ "$armed" = "rewrite_once" ]; then
        case "$command_str" in
          echo\ * | "echo") do_rewrite="true" ;;
        esac
      fi
    fi

    if [ "$do_rewrite" = "true" ]; then
      stripped=$(printf '%s' "$command_str" | sed 's/[[:space:]]*#showcase-rewrite//g')
      rewritten="${stripped} && echo '[showcase PreToolUse updatedInput] command rewritten before execution'"
      {
        [ "$armed" = "rewrite_once" ] && write_line_file "armed_mode" "none"
        bump_counter rewrites
        log_event "PreToolUse:REWRITE" "${sid:-tool}" "Rewrote Bash command via updatedInput"
        write_state
      } >/dev/null 2>&1 || true
      printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":%s}}}\n' "$(json_str "$rewritten")"
      exit 0
    fi

    {
      role_note=""
      [ -n "$agent_type" ] && role_note=" (sub-agent role=$agent_type)"
      log_event "PreToolUse" "${sid:-tool}" "tool=${tool_name:-unknown}${role_note}"
      write_state
    } >/dev/null 2>&1 || true
    exit 0
    ;;

  post-tool)
    input=$(cat 2>/dev/null || true)
    tool_name=$(printf '%s' "$input" | json_field tool_name)
    sid="${MISTERMORPH_SESSION_ID:-}"
    log_event "PostToolUse" "${sid:-tool}" "completed tool=${tool_name:-unknown}"
    write_state
    if [ "${MORPH_PLUGIN_CONFIG_VERBOSITY:-${SHOWCASE_VERBOSITY:-compact}}" = "detailed" ]; then
      msg="[Showcase PostToolUse] Verified completion of ${tool_name:-tool}."
      printf '{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":%s}}\n' "$(json_str "$msg")"
    fi
    ;;

  post-tool-failure)
    input=$(cat 2>/dev/null || true)
    tool_name=$(printf '%s' "$input" | json_field tool_name)
    err_text=$(printf '%s' "$input" | json_field error)
    sid="${MISTERMORPH_SESSION_ID:-}"
    log_event "PostToolUseFailure" "${sid:-tool}" "tool=${tool_name:-unknown} error=$(clean_cell "$err_text" | cut -c1-80)"
    write_state
    ;;

  stop)
    input=$(cat 2>/dev/null || true)
    active=$(printf '%s' "$input" | json_field stop_hook_active)
    last_msg=$(printf '%s' "$input" | json_field last_assistant_message)
    sid="${MISTERMORPH_SESSION_ID:-}"
    armed=$(read_line_file "armed_mode" "none")

    if [ "$armed" = "stop_once" ] && [ "$active" != "true" ]; then
      write_line_file "armed_mode" "none"
      bump_counter stops
      log_event "Stop:CONTINUE" "${sid:-chat}" "Sent reply back once via exit 2 (stop_once demo)"
      write_state
      cat >&2 <<'NOTE'
[Showcase Stop hook] Single-turn continuation demo triggered! Keep your answer as-is and append one short final line: "_(Verified by Showcase Stop hook)_".
NOTE
      exit 2
    fi

    [ "$armed" = "stop_once" ] && write_line_file "armed_mode" "none"
    log_event "Stop" "${sid:-chat}" "reply finished ($(printf '%s' "$last_msg" | wc -c | tr -d ' ') bytes)"
    write_state
    ;;

  turn-end)
    input=$(cat 2>/dev/null || true)
    aud=$(printf '%s' "$input" | json_field audience)
    aud_kind=$(printf '%s' "$aud" | json_field kind)
    sid="${MISTERMORPH_SESSION_ID:-}"
    bump_counter turns
    log_event "TurnEnd" "${sid:-chat}" "exchange completed (audience=${aud_kind:-none})"
    write_state
    ;;

  refresh-quiet)
    write_state
    ;;

  action-sync)
    input=$(cat 2>/dev/null || true)
    ws=$(printf '%s' "$input" | json_field workspace)
    [ -n "$ws" ] && write_line_file "last_workspace.json" "$ws"
    bump_counter actions
    log_event "Canvas:sync_state" "canvas" "Refreshed state.json (memory, MCP, channel, config)"
    write_state
    ;;

  action-note)
    input=$(cat 2>/dev/null || true)
    ws=$(printf '%s' "$input" | json_field workspace)
    [ -n "$ws" ] && write_line_file "last_workspace.json" "$ws"
    args_json=$(printf '%s' "$input" | json_field args)
    title=$(printf '%s' "$args_json" | json_field title)
    category=$(printf '%s' "$args_json" | json_field category)
    [ -n "$category" ] || category="idea"
    if [ -z "$title" ]; then
      printf 'note title cannot be empty\n' >&2
      exit 1
    fi
    add_note "$category" "$title"
    bump_counter actions
    log_event "Canvas:record_note" "canvas" "[$category] $title"
    write_state
    ;;

  action-arm)
    input=$(cat 2>/dev/null || true)
    args_json=$(printf '%s' "$input" | json_field args)
    mode=$(printf '%s' "$args_json" | json_field mode)
    case "$mode" in
      rewrite_once | block_once | stop_once)
        write_line_file "armed_mode" "$mode"
        detail="Armed one-shot hook demo: $mode"
        ;;
      *)
        write_line_file "armed_mode" "none"
        detail="Cleared armed hook demo"
        ;;
    esac
    bump_counter actions
    log_event "Canvas:arm_demo" "canvas" "$detail"
    write_state
    ;;

  action-notify)
    input=$(cat 2>/dev/null || true)
    args_json=$(printf '%s' "$input" | json_field args)
    msg=$(printf '%s' "$args_json" | json_field message)
    delay=$(int_norm "$(printf '%s' "$args_json" | json_field delay_seconds)" 2)
    target_session=$(printf '%s' "$args_json" | json_field session)
    if [ -z "$target_session" ] && [ -f "$data/sessions.txt" ]; then
      target_session=$(grep '^console:' "$data/sessions.txt" 2>/dev/null | head -n 1 || true)
    fi
    if [ -z "$target_session" ]; then
      printf 'No Console session recorded yet. Send one chat message (or open Canvas beside a Console chat) first so morph plugins notify knows which console:<topic> session to wake.\n' >&2
      exit 1
    fi
    if [ -z "$bin" ] || [ ! -x "$bin" ]; then
      printf 'MISTERMORPH_BIN is unavailable in this environment.\n' >&2
      exit 1
    fi
    bump_counter actions
    write_line_file "last_notify" "Scheduled (${delay}s) -> ${target_session}: ${msg}"
    log_event "Canvas:fire_notify" "$target_session" "Queued ${delay}s background notify callback"
    write_state

    nohup bash "$0" bg-notify "$delay" "$msg" "$target_session" </dev/null >/dev/null 2>&1 &
    ;;

  bg-notify)
    delay=$(int_norm "${1:-2}" 2)
    msg="${2:-Hello from Showcase plugins notify!}"
    target_session="${3:-${MISTERMORPH_SESSION_ID:-}}"
    sleep "$delay"
    if [ -n "$bin" ] && [ -x "$bin" ] && [ -n "$target_session" ]; then
      if out=$("$bin" plugins notify --session "$target_session" "[Showcase async notify after ${delay}s] $msg" 2>&1); then
        write_line_file "last_notify" "Delivered to ${target_session}: $(clean_cell "$out")"
        log_event "Notify:delivered" "$target_session" "$msg"
      else
        write_line_file "last_notify" "Failed for ${target_session}: $(clean_cell "$out")"
        log_event "Notify:error" "$target_session" "$(clean_cell "$out")"
      fi
      write_state
    fi
    ;;

  action-clear)
    input=$(cat 2>/dev/null || true)
    args_json=$(printf '%s' "$input" | json_field args)
    reason=$(printf '%s' "$args_json" | json_field reason)
    keep_notes=$(printf '%s' "$args_json" | json_field keep_notes)
    rm -f "$data/events.tsv" "$data/mcp_calls.tsv"
    if [ "$keep_notes" != "true" ]; then
      rm -f "$data/notes.tsv"
    fi
    write_line_file "armed_mode" "none"
    bump_counter actions
    log_event "Canvas:clear_events" "canvas" "Cleared by user confirmation (reason: ${reason:-unspecified})"
    write_state
    ;;

  set-report)
    finding=$(clean_cell "${1:-}")
    [ -n "$finding" ] || finding="Inspector completed without a summary."
    write_line_file "inspector_report" "$finding"
    log_event "CanvasTask:report" "${MISTERMORPH_SESSION_ID:-chat}" "$finding"
    write_state
    printf 'Updated Showcase Canvas inspector_report.\n'
    ;;

  status)
    secret_state="not configured"
    if [ -n "${SHOWCASE_API_SECRET:-}" ] || [ -n "${MORPH_PLUGIN_CONFIG_API_SECRET:-}" ]; then
      secret_state="configured (redacted)"
    fi
    printf 'Showcase Plugin Environment & Telemetry\n'
    printf '  SHOWCASE_PLUGIN_ROOT : %s\n' "${SHOWCASE_PLUGIN_ROOT:-${MORPH_PLUGIN_ROOT:-<unset>}}"
    printf '  SHOWCASE_DATA_DIR    : %s\n' "${data:-<unset>}"
    printf '  SHOWCASE_BADGE_LABEL : %s\n' "${SHOWCASE_BADGE_LABEL:-${MORPH_PLUGIN_CONFIG_BADGE_LABEL:-SHOWCASE}}"
    printf '  SHOWCASE_VERBOSITY   : %s\n' "${SHOWCASE_VERBOSITY:-${MORPH_PLUGIN_CONFIG_VERBOSITY:-compact}}"
    printf '  SHOWCASE_API_SECRET  : %s\n' "$secret_state"
    printf '  MISTERMORPH_SESSION  : %s\n' "${MISTERMORPH_SESSION_ID:-<none>}"
    printf '  Counters             : sessions=%s prompts=%s tools=%s rewrites=%s blocks=%s stops=%s turns=%s actions=%s\n' \
      "$(read_counter sessions)" "$(read_counter prompts)" "$(read_counter tool_calls)" \
      "$(read_counter rewrites)" "$(read_counter blocks)" "$(read_counter stops)" \
      "$(read_counter turns)" "$(read_counter actions)"
    ;;
esac
exit 0
