# WeCom 4/4 — Switch Console to built-in channel-wecom and retire the Go transport

## lyric · 2027-01-01 14:57

Ready for new/ when FT416, FT417 and FT418 are merged into master. The build runner starts from master and does not resolve dependencies between board items. This card owns the production switch.

### Integration

- Register internal/plugins/builtin/channel-wecom using the existing channel ID and contact prefixes. Connect FT417 to FT418 and the pairing flow selected in FT416. Reserve the built-in identity. Expose one Settings entry with connection status, pairing, revoke, reconnect and existing task, approval, reminder and resend controls.
- Maintain upgrades from wecom.*, existing environment overrides, secret references, console.managed_runtimes, protected binding state, conversation keys, contacts and scheduled targets. Preserve the disabled state. An unchanged installation must not require re-pairing. Handle invalid or incompatible state explicitly and fail closed.
- Switch ownership once. Stop the old reader before the plugin opens a socket. Remove the superseded Go protocol, socket and duplicated runtime paths once parity is covered. Keep the host authorization and delivery guarantees, minimal compatibility readers and one source of truth for binding state. Rollback must not restore revoked authority.
- Update docs/channels/wecom.md, plugin inventory, configuration examples, relevant schema contracts, examples and Console strings. Document upgrade and rollback. No unrelated channel rewrites or Awareness redesign.

### Acceptance

Cover fresh install, upgrade of an already bound installation, disabled and revoked installations, one active connection, private replies, tool approval and denial, confirmed_chat, reminders, uncertain delivery and reconnect. Use sanitized fixtures in automation. Include a separate owner-run real-bot checklist and distinguish observed results from pending checks. Do not contact a live bot or send messages during automated tests.
