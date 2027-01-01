# WeCom

Mister Morph can run as a paired private WeCom (Enterprise WeChat) assistant channel inside Console. It connects outbound over TLS WebSocket to WeCom's Intelligent Robot endpoint (`wss://openws.work.weixin.qq.com`). There is no public webhook to host.

Only private (1:1) chats with the paired owner are supported. Group, quoted, and media messages are ignored or answered with a plain-text notice.

## Connect and pair the bot

WeCom pairing and channel controls require Console authentication (`console.password` or `console.password_hash`).

1. Open **Settings → Channels → WeCom** in a signed-in Console.
2. Enter the dedicated Intelligent Robot's **Bot ID** and **Bot Secret** (or supply `MISTER_MORPH_WECOM_BOT_ID` and `MISTER_MORPH_WECOM_BOT_SECRET` via environment variables). The secret is stored in the system keyring as `${secret:...}` and is never revealed back to the browser.
3. Turn on **Run in Console** (adds `"wecom"` to `console.managed_runtimes`) and save.
4. Once the status reads **Connected, awaiting pairing**, the pane shows the pairing steps. Nothing has to be created in the Console, and you do not need to know any WeCom user ID.
5. In WeCom, open a private chat with the bot and send `/pair` as a message on its own.
6. The bot replies in that chat with a one-time code (`XXXX-XXXX`), valid for 5 minutes.
7. Type or paste the code into **Pairing code** in the Console and choose **Check code**. The Console shows the account the code was issued to: bot ID, organization (if present) and user ID.
8. If that is your account, choose **Confirm this owner**. Otherwise choose **This is not me**.

Once paired, the pane shows the bound identity and **Revoke pairing**.

Pairing grants owner access to the assistant. In standard paired mode the owner can chat with the agent, run its tools in the configured workspace, approve actions, and receive reminders and proactive messages; in confirmed chat mode the owner gets a text-only chat. Only enter a code that you received yourself in your own WeCom chat. Never enter a code that someone else gave you: it would make that person the owner.

Pairing state is stored in `file_state_dir/wecom.json` (protected from agent file tools). Changing credentials, switching access modes, or clicking **Revoke pairing** revokes the active binding and clears pending channel state. A binding made by an earlier version stays valid: the stored format did not change.

### How pairing is protected

- **The Console decides.** The signed-in Console is the only place an owner can be bound, and it binds only the account it displayed, after an explicit confirmation. Nobody becomes owner by being the first to write to the bot, and a message from WeCom can never confirm itself.
- **The code proves which chat is yours.** `/pair` must be a standalone private text message. Quoted messages, group chats, media, and `/pair` with anything after it are ignored. The request is consumed before the model, history, reminder jobs and delivery; an unpaired bot answers nothing else.
- **One fixed reply, no delivery privilege.** The code is sent as a single passive stream reply to the `/pair` callback itself (`aibot_respond_msg` with that callback's `req_id`). WeCom allows such a reply to any sender, so the unpaired sender gets no proactive send (`aibot_send_msg`), no outbox entry, and no other text. If the reply cannot be written once, within the callback window, or WeCom rejects it, the request is dropped.
- **Ephemeral and single-use.** A pending request lives only in memory and is scoped to the sender, the bot, the organization and the live connection. It expires after 5 minutes, allows 5 code attempts in the Console, and a code is accepted once. The code is stored only as a keyed digest and never appears in the Console API, the state file, history or logs.
- **First request wins.** While a request is pending, `/pair` from another account (or a repeat from the same one) is ignored: it cannot replace the pending code or the candidate. If someone else holds the request, wait for it to expire (at most 5 minutes) or for the attempts to run out, then send `/pair` again.
- **Invalidated on change.** A disconnect or reconnect, disabling the channel, a credential or access-mode change, **Clear conversation**, **Revoke pairing** and a Console restart all discard the pending request. A code from before any of these is refused.

Earlier versions went the other way: the Console created a code and the user sent `/pair <code>` to the bot. That direction was removed. It was kept only as the fallback in case answering an unpaired sender needed general pre-binding delivery privileges, and it does not: the passive reply above is bound to one callback and carries one fixed text. The new direction also means the secret never has to be typed into a chat, and the candidate is known from the moment of the request instead of from a second message.

## Configuration

```yaml
console:
  managed_runtimes: ["wecom"]

wecom:
  bot_id: ""            # or MISTER_MORPH_WECOM_BOT_ID
  bot_secret: ""        # Console secret store or MISTER_MORPH_WECOM_BOT_SECRET
  confirmed_chat: false # private text-only chat; confirm each request within 60s, no tools
```

## Access modes

- **Standard paired mode** (`confirmed_chat: false`): accepts private text messages from the paired owner with replay and receipt deduplication. Turns run through Morph's agent loop using the configured workspace (`workspace_dir` / workspace attachments), tools (`tools.read_file`, `tools.bash`), and Guard, supporting passive replies, multi-part proactive delivery, Console-approved tool actions, and scheduled reminders.
- **Confirmed chat mode** (`confirmed_chat: true`): text-only private chat with no tools, no proactive delivery, and no reminders. Each message receives a 60-second `/confirm <code>` challenge that must be echoed with the exact original text before reaching the model.

## Behavior and controls

- Each inbound message is deduplicated by a keyed 7-day receipt ledger to prevent replay across disconnects and restarts.
- Replies within the callback window use passive stream replies; longer or delayed tasks use proactive Markdown delivery (split automatically to fit WeCom's 20,480-byte frame limit).
- If another process connects with the same bot credentials (`displaced`) or credentials fail (`credentials_rejected`), fix the issue and choose **Reconnect** in Console.
- From **Settings → Channels → WeCom**, the signed-in owner can approve or deny pending Guard actions, stop running tasks, trigger a single confirmed resend for an unacknowledged part, assign a scheduled reminder job to the paired WeCom target, clear recent turns, or revoke pairing.
- In standard paired mode, `/clear` clears recent channel turns and pending work, and `/approve <id>` / `/deny <id>` resolve pending approvals.
- Once an owner is paired, `/pair` is not a pairing request any more: it is ignored like any other unknown command, from the owner and from anyone else.

## Identity and routing

- Conversation key: `wecom:<installation>:<binding>`
- Contact/user ref: `wecom_user:<binding>`
- Direct target for reminders and `contacts_send`: `wecom:<binding>`
