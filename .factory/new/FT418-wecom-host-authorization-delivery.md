# WeCom 3/4 — Separate host authorization and reliable delivery from the Go socket

## lyric · 2027-01-01 14:57

Prepare the host side of the migration against the current transport, using a fake transport for checks. This can proceed independently of the pairing UX (FT416) and JavaScript implementation (FT417). Leave the pairing command, Console form and active socket implementation unchanged here.

### Scope

- Inspect internal/wecom/{live,approval,jobs,outbox,state,runtime}.go, consolecmd/wecom.go and internal/channelruntime/pluginchannel. Separate the smallest necessary inbound, outbound and acknowledgement operations from the concrete socket. Reuse existing checks and stores. Avoid another task runner or a general process API.
- Before admitting ordinary messages, resolve the current binding from trusted installation, bot, organization and sender identity. Preserve the seven-day receipt ledger, freshness and connection checks. In paired mode, ordinary plugin owner flags and owner lists cannot bypass the binding. Unpaired strangers do not get contact sessions.
- Retain binding and authorization epoch checks at execution, approval resume and send time. Preserve Guard, scoped tools, history isolation, stop, clear, proactive sends, contacts_send and reminder target validation. Preserve confirmed_chat's per-message proof, lack of tools and ban on proactive delivery and reminders.
- Preserve persistent part and ACK state, bounded passive response time, uncertain delivery and explicit resend. Disconnect, disable and revoke have distinct effects. Rebinding the same sender never resurrects stale work. Keep existing protected state and identifiers.

### Acceptance

With a fake transport demonstrate that revoke while waiting for approval, reconnect during delivery, delayed ACK, duplicate inbound and stale reminder target do not produce unauthorized actions or duplicate sends. Preserve current Go transport behavior and cover only meaningful gaps. Document the host contract needed for FT419. If a shared manifest or host contract changes, update the corresponding schemas, examples and documentation in the same change.
