# WeCom

Mister Morph can run as a paired private WeCom (Enterprise WeChat) assistant channel inside Console. It connects outbound over TLS WebSocket to WeCom's Intelligent Robot endpoint (`wss://openws.work.weixin.qq.com`). There is no public webhook to host.

Only private (1:1) chats with the paired owner are supported. Group, quoted, and media messages are ignored or answered with a plain-text notice.

## Connect and pair the bot

WeCom pairing and channel controls require Console authentication (`console.password` or `console.password_hash`).

1. Open **Settings → Channels → WeCom** in a signed-in Console.
2. Enter the dedicated Intelligent Robot's **Bot ID** and **Bot Secret** (or supply `MISTER_MORPH_WECOM_BOT_ID` and `MISTER_MORPH_WECOM_BOT_SECRET` via environment variables). The secret is stored in the system keyring as `${secret:...}` and is never revealed back to the browser.
3. Turn on **Run in Console** (adds `"wecom"` to `console.managed_runtimes`) and save.
4. Once connected, click **Create pairing code** and send the exact `/pair <code>` command as a standalone private text message to the bot within 5 minutes.
5. Verify the candidate bot ID, organization (if present), and user ID in the Console, then click **Confirm this owner**.

Pairing state is stored in `file_state_dir/wecom.json` (protected from agent file tools). Changing credentials, switching access modes, or clicking **Revoke pairing** revokes the active binding and clears pending channel state.

## Configuration

```yaml
console:
  managed_runtimes: ["wecom"]

wecom:
  bot_id: ""            # or MISTER_MORPH_WECOM_BOT_ID
  bot_secret: ""        # Console secret store or MISTER_MORPH_WECOM_BOT_SECRET
  confirmed_chat: false # private text-only chat; confirm each request within 60s, no tools
  confirmed_owner: false # owner mode; per-request confirmation or signed-in Console session
  owner_workspace: ""   # optional absolute folder separate from state/cache for workspace tools
  host_actions: false   # allow Guard-approved foreground shell commands in owner_workspace
  heartbeat: false      # opt in to Console heartbeat text summaries
```

## Access modes

- **Standard paired mode** (`confirmed_chat: false`, `confirmed_owner: false`): accepts private text messages from the paired owner with replay/receipt deduplication, routes turns through Morph's agent loop and Guard, and supports passive replies, multi-part proactive delivery, Console-approved tool actions, reminders, and optional heartbeat summaries.
- **Confirmed chat mode** (`confirmed_chat: true`): text-only private chat with no tools, no proactive delivery, no reminders, and no heartbeat. Each message receives a 60-second `/confirm <code>` challenge that must be echoed with the exact original text before reaching the model. Takes precedence if both `confirmed_chat` and `confirmed_owner` are enabled.
- **Confirmed owner mode** (`confirmed_owner: true`): requires `guard.enabled` and `guard.redaction.enabled`. Each request requires a 60-second `/confirm <code>` confirmation and uses only the optional `wecom.owner_workspace` (and `wecom.host_actions` with Guard approvals). When Console authentication is active, the signed-in owner can also enable a **Direct Console session** from the WeCom panel to route private turns into a dedicated Morph Console topic using Morph's standard runtime, memory, skills, tools, and Guard.

## Behavior and controls

- Each inbound message is deduplicated by a keyed 7-day receipt ledger to prevent replay across disconnects and restarts.
- Replies within the callback window use passive stream replies; longer or delayed tasks use proactive Markdown delivery (split automatically to fit WeCom's 20,480-byte frame limit).
- If another process connects with the same bot credentials (`displaced`) or credentials fail (`credentials_rejected`), fix the issue and choose **Reconnect** in Console.
- From **Settings → Channels → WeCom**, the signed-in owner can approve or deny pending Guard actions, stop running tasks, trigger a single confirmed resend for an unacknowledged part, assign a scheduled reminder job to the paired WeCom target, clear recent turns, or revoke pairing.
- In standard paired mode, `/clear` clears recent channel turns and pending work, and `/approve <id>` / `/deny <id>` resolve pending approvals.

## Identity and routing

- Conversation key: `wecom:<installation>:<binding>`
- Contact/user ref: `wecom_user:<binding>`
- Direct target for reminders and `contacts_send`: `wecom:<binding>`
