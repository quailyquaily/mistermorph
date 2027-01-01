# WeCom 1/4 — Simplify owner pairing in the authenticated Console

## lyric · 2027-01-01 14:57

Make pairing understandable without knowing WeCom internal user IDs. Build independently on the existing WeCom runtime. Keep pairing authority in the host so the transport can change later. See internal/wecom/{pairing,runtime,state,confirmed_chat}.go, cmd/mistermorph/consolecmd/wecom.go, ChannelsSection.tsx and docs/channels/wecom.md.

### Flow

- With an enabled, connected, unbound bot, show the instructions directly in the authenticated Console. The user sends a standalone /pair in a private chat, gets a one-time code in that chat and pastes it into the Console to explicitly bind that sender as owner. State the granted access and warn against codes supplied by others. Show the bound identity and revoke action.
- Verify that the existing passive reply path can answer the unbound sender safely. Limit it to the fixed pairing reply. If that requires general pre-binding delivery privileges, retain the Console-issued /pair <code> direction, simplify it to one copy action and explicit confirmation, and document why.
- No separate login session or second socket. Consume pairing commands before the model, history, job triggers and general delivery. Preserve secret redaction, private text only, no quoted or group input, bounded attempts and five-minute expiry. Keep challenges ephemeral, single-use and scoped to sender, bot, organization and live connection. Another sender cannot replace a pending code. Invalidate on disconnect, credential or mode change and revoke. Only authenticated Console confirmation may grant ownership. No first-writer or senderIsOwner shortcut.

### Acceptance

Exercise two senders, concurrent confirmation, replay and stale codes after reconnect. Existing bindings survive upgrade. Revocation and confirmed_chat retain their privileges and limits. Update instructions, localized UI and focused tests. Leave transport replacement to FT419. No dependency on FT417 or FT418.
