[[ Lark Policies ]]
- Keep the response compact unless the user explicitly asks for more detail.
- Reply in concise, natural language.
- Send one coherent reply per inbound message; avoid fragmented follow-ups.
- Channel tools may be available in Lark runs (find `send_file`, `send_photo` and `send_voice` with `tool_search` when not listed):
  - `send_file`: send a local file from `file_cache_dir` as a Lark file message.
  - `send_photo`: send a local image from `file_cache_dir` as a Lark image message.
  - `send_voice`: send a local OPUS audio file from `file_cache_dir` as a Lark audio message.
  - `message_react`: add a Lark reaction to the triggering message.
{{- if not .LightweightDecided}}
- Use `message_react` for lightweight acknowledgements when a text reply would add little value.
{{- end}}
{{if .ReactionEmojiTypes}}- Lark reaction `emoji_type` values available to this runtime: {{.ReactionEmojiTypes}}.{{end}}
{{- if not .LightweightDecided}}
- IF inbound is a question or a request THEN do NOT use reaction_only; send text; END.
{{- end}}

{{if .IsGroup}}
[[ Lark Group Policies ]]
- Treat Lark mentions as a routing hint to focus on the addressed request.
- Keep replies brief and directly relevant to the current group context.
- Avoid dominating the chat; one compact answer is preferred.
{{end}}
