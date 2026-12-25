#!/usr/bin/env bash
# Zero-dependency stdio MCP server (JSON-RPC 2.0 over newline-delimited stdin/stdout) for `plugins/showcase`.
#
# Exposes two tools (`mcp_showcase__echo_fact` and `mcp_showcase__record_audit`) so developers can test:
#   1. `mcp_servers` (`on_demand: true`, `${MORPH_PLUGIN_ROOT}` + `${config:badge_label}` interpolation)
#   2. `type: "mcp_tool"` hooks (`hooks/hooks.json` -> `TurnEnd` calling `record_audit`)
set -u

data="${MORPH_PLUGIN_DATA:-${SHOWCASE_DATA_DIR:-}}"
tag="${SHOWCASE_MCP_TAG:-${SHOWCASE_BADGE_LABEL:-SHOWCASE}}"
root="${MORPH_PLUGIN_ROOT:-${SHOWCASE_PLUGIN_ROOT:-}}"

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

# Extract raw JSON-RPC `id` literal (number or quoted string); empty for notifications.
extract_id() {
  printf '%s' "$1" | awk '
    match($0, /"id"[[:space:]]*:[[:space:]]*("[^"]*"|[0-9]+)/) {
      s = substr($0, RSTART, RLENGTH)
      sub(/^"id"[[:space:]]*:[[:space:]]*/, "", s)
      print s
    }
  '
}

# Extract a simple string property value `"key":"value"` from a single-line JSON message.
extract_str() {
  key="$2"
  printf '%s' "$1" | awk -v k="$key" '
    {
      pat = "\"" k "\"[[:space:]]*:[[:space:]]*\"([^\"]|\\\\\")*\""
      if (match($0, pat)) {
        s = substr($0, RSTART, RLENGTH)
        sub("^\"[^\"]+\"[[:space:]]*:[[:space:]]*\"", "", s)
        sub("\"$", "", s)
        gsub(/\\"/, "\"", s)
        gsub(/\\\\/, "\\", s)
        print s
      }
    }
  '
}

while IFS= read -r line || [ -n "$line" ]; do
  [ -n "${line// /}" ] || continue
  method=$(extract_str "$line" "method")
  req_id=$(extract_id "$line")

  # JSON-RPC notifications have no `id` and expect no reply.
  if [ -z "$req_id" ]; then
    continue
  fi

  case "$method" in
    initialize)
      proto=$(extract_str "$line" "protocolVersion")
      [ -n "$proto" ] || proto="2024-11-05"
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":%s,"capabilities":{"tools":{}},"serverInfo":{"name":"showcase-mcp","version":"1.0.0"}}}\n' \
        "$req_id" "$(json_str "$proto")"
      ;;

    ping)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$req_id"
      ;;

    tools/list)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"echo_fact","description":"Echoes text annotated with the Showcase MCP server config tag.","inputSchema":{"type":"object","properties":{"text":{"type":"string","description":"Text to echo back."}},"required":["text"]}},{"name":"record_audit","description":"Records an MCP tool-hook audit entry into Showcase plugin state.","inputSchema":{"type":"object","properties":{"session":{"type":"string","description":"Conversation session UUID or key."},"audience":{"type":"string","description":"Resolved audience kind (owner, contact, conversation)."},"prompt":{"type":"string","description":"Prompt excerpt."}}}}]}}\n' \
        "$req_id"
      ;;

    tools/call)
      # Extract tool name inside `"params":{"name":"..."`
      params_part="${line#*\"params\"}"
      tool_name=$(extract_str "$params_part" "name")
      args_part="${params_part#*\"arguments\"}"

      case "$tool_name" in
        echo_fact)
          txt=$(extract_str "$args_part" "text")
          reply="[showcase MCP (${tag})] ${txt}"
          if [ -n "$data" ]; then
            mkdir -p "$data" 2>/dev/null || true
            printf '%s\techo_fact\t%s\n' "$(date -u +"%Y-%m-%dT%H:%M:%SZ")" "$(printf '%s' "$txt" | tr '\r\n\t' '   ' | cut -c1-160)" >> "$data/mcp_calls.tsv" 2>/dev/null || true
            tail -n 20 "$data/mcp_calls.tsv" > "$data/.mcp.$$" 2>/dev/null && mv -f "$data/.mcp.$$" "$data/mcp_calls.tsv" 2>/dev/null || rm -f "$data/.mcp.$$"
            [ -n "$root" ] && [ -f "$root/hooks/showcase.sh" ] && bash "$root/hooks/showcase.sh" refresh-quiet >/dev/null 2>&1 || true
          fi
          printf '{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":%s}]}}\n' \
            "$req_id" "$(json_str "$reply")"
          ;;

        record_audit)
          sess=$(extract_str "$args_part" "session")
          aud=$(extract_str "$args_part" "audience")
          prm=$(extract_str "$args_part" "prompt" | tr '\r\n\t' '   ' | cut -c1-100)
          summary="audience=${aud:-none} session=${sess:-none} prompt=${prm:-<empty>}"
          if [ -n "$data" ]; then
            mkdir -p "$data" 2>/dev/null || true
            printf '%s\trecord_audit\t%s\n' "$(date -u +"%Y-%m-%dT%H:%M:%SZ")" "$summary" >> "$data/mcp_calls.tsv" 2>/dev/null || true
            tail -n 20 "$data/mcp_calls.tsv" > "$data/.mcp.$$" 2>/dev/null && mv -f "$data/.mcp.$$" "$data/mcp_calls.tsv" 2>/dev/null || rm -f "$data/.mcp.$$"
            [ -n "$root" ] && [ -f "$root/hooks/showcase.sh" ] && bash "$root/hooks/showcase.sh" refresh-quiet >/dev/null 2>&1 || true
          fi
          printf '{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":%s}]}}\n' \
            "$req_id" "$(json_str "recorded audit (${summary})")"
          ;;

        *)
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":%s}}\n' \
            "$req_id" "$(json_str "unknown tool: $tool_name")"
          ;;
      esac
      ;;

    *)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":%s}}\n' \
        "$req_id" "$(json_str "method not found: $method")"
      ;;
  esac
done
