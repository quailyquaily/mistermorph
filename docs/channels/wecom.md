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

## Host contract for a transport

The channel has two sides. The **host** (`internal/wecom`: `state.go`, `runtime.go`, `approval.go`, `jobs.go`, `outbox.go`, `live.go`) owns the binding, the authorization epoch, the receipt ledger, tasks, approvals, reminders and the outbox, all in `wecom.json`. A **transport** only moves messages. The Go socket (`session.go`, `protocol.go`) is the transport in use; `host.go` holds the operations any transport uses, and `Runtime.Run` adapts the socket's frames to them. Nothing in the pairing flow, the Console form or the socket changes with this split.

A transport holds at most one subscribed connection. It names each connection with a fresh unguessable **generation**, reports `connected` only after the platform accepted the subscription, and reports any other status as soon as the connection is gone. It then uses three operations.

### Inbound: `accept(generation, record)`

The record carries platform identity and content only:

| Field | Meaning |
| --- | --- |
| `Bot` | Robot the message was sent to |
| `Organization` | Sender's organization, or absent |
| `Sender` | Platform user ID |
| `MessageID` | Platform message ID, unique per robot |
| `RequestID` | Callback request a passive reply must answer |
| `Created` | Platform send time in Unix seconds, or absent |
| `Type` | `text`, `voice`, `image`, `mixed`, `file` or `video` |
| `Text` | Content, for `text` only |
| `Quoted` | The message quotes another one |

The transport passes on private (1:1) messages only and decodes them strictly: a frame with a repeated key, or with a key that differs from a field name only by case folding (`MSGID`, `mſgid`), is dropped, not normalized. The host checks the record again (identifier syntax, the configured robot, a type it knows, text present exactly for `text`) and drops what fails.

The record has no owner flag, role or owner list, and the host reads none. Admission is decided in one store transaction, from the durable state:

1. The channel is enabled and the connection is the live one (`connected`, same generation).
2. A binding exists and matches the record's robot, organization (or its absence) and sender exactly.
3. If the record is dated, it was sent after the binding was activated, not in the future, and at most 5 minutes ago.
4. The receipt for robot + message ID is new. It is reserved for 7 days in the same write as the work it admits, so a redelivery on the same connection, on a new one, after a restart or after re-pairing admits nothing.

A record that fails 1–3 changes no state: no receipt, no task, no history turn, no contact, no reply. This is the only owner authority for WeCom. The generic plugin channel runtime treats a sender as the owner when the plugin sets `senderIsOwner` on a message or the channel's settings list the sender under `owner_user_ids` / `owners` (`internal/channelruntime/pluginchannel/runtime.go`); a WeCom transport must hand its messages to `accept` and must not route them through that path, so neither setting can stand in for the binding, and a stranger never gets a contact session.

Confirmed chat mode uses the same entry and the same binding check, then asks for its per-message `/confirm` proof; the challenge and the unconfirmed text stay in memory.

### Outbound: `deliver(generation, sink)`

The transport calls `deliver` on its connection a few times a second (the socket does so every 200 ms). The host hands the sink at most one new write per delivery, in order:

| Field | Meaning |
| --- | --- |
| `Command` | `aibot_respond_msg` (finished passive reply) or `aibot_send_msg` (proactive Markdown part) |
| `Request` | Correlation ID: the inbound `RequestID` for a reply, a fresh ID for a part |
| `Stream` | Stream to finish (reply only) |
| `Recipient` | The bound owner's platform user ID (part only) |
| `Content` | At most 20,480 bytes; parts also fit the configured proactive limit |

Before each call to the sink the host rechecks the delivery's binding handle and epoch and records a durable attempt (generation, request, part). The sink writes once, within 5 seconds, and never reuses a `Request` on one connection. It returns nil when the write left, an error wrapping "not written" when it certainly did not (a proactive part is then retried after 2 s, 10 s and 60 s), and any other error when it cannot tell.

A passive reply belongs to the connection and callback that asked: it is written only on that generation and within 5 seconds of the message (a status or approval notice within 5 seconds of being raised), otherwise it expires unsent. Proactive parts outlive a connection. A challenge of confirmed chat mode is written once and never retried.

### Acknowledgement: `acknowledge(generation, result)`

The transport reports the platform's answer to a write with its `Request`, the command if the answer names one, and one of:

- **accepted** — the part counts; the next part becomes due, or the delivery is complete.
- **rejected** — the attempt failed; nothing is resent automatically.
- **uncertain** — the transport gave up waiting. The host takes the same step by itself when an attempt has had no answer for 5 seconds, or when its connection is gone.

An answer is applied only on the live connection and only to an attempt made on it. An uncertain part is never resent automatically and blocks the parts after it. The owner may confirm **one** resend of that part in Console; it is a new attempt with a new `Request`, and it is spent even if it goes uncertain too. A definite answer that arrives late for an uncertain attempt still counts, once: it advances the delivery only if its part is the next one, a repeated answer changes nothing, and when two attempts of one part may both have arrived the delivery is marked `duplicate_risk`.

### Checks the host keeps after admission

The scope captured at admission is the pair (binding handle, epoch). It is compared with the current state again, under the store lock:

- **Execution** — when a task is claimed, and before each model run and host action (`StartAction`), together with the live generation, the conversation key and the one-hour task lifetime.
- **Approval** — when an approval is created, read, decided, expired and consumed. `/approve` in chat and **Approve** in Console both go through it; a grant is consumed once, by the task it was created for.
- **Send** — when a result is committed, when each part is written, when an answer is settled, and inside a captured `contacts_send` / owner send (which also expires after one hour).
- **Reminders** — when a job is assigned, when a run is reserved, before the run, when its result is committed and before each write, together with the job's target, revision and definition in the job store.

Confirmed chat mode additionally refuses host actions, approvals, proactive sends, `contacts_send`, reminder targets and resends outright.

### Disconnect, disable, revoke

| Event | Binding and history | Unfinished work | Finished proactive deliveries |
| --- | --- | --- | --- |
| **Disconnect** (connection lost, displaced, credentials rejected) | Kept, same epoch | Running, pending and approval-waiting tasks are interrupted for good; passive replies and notices of that connection expire; an attempt in flight becomes uncertain | Kept; sent on the next connection |
| **Disable** (channel switched off) | Kept, new epoch | Cleared | Cleared |
| **Revoke** (Revoke pairing, changed credentials, changed access mode) | Binding, history and reminder targets removed, new epoch | Cleared | Cleared |

The receipt ledger survives all three. Pairing again, even with the same sender, creates a new binding handle under the new epoch, so the conversation key, contact ref and direct target change, and no task, approval, delivery, captured send, resend offer or reminder of the old binding matches the new one.
