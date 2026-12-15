# WeCom V1 setup and pilot gates

WeCom is a managed private Intelligent Robot channel. It is disabled by default.
The Console owns one outbound TLS WebSocket to WeCom's public-cloud endpoint.

1. Configure a Console password and sign in. Open **Settings → Channels → WeCom**.
2. Save the dedicated robot's Bot ID and Bot Secret. The Console stores the
   secret in the OS secret store and does not reveal it. An installation can
   also manage the credentials through the corresponding
   `MISTER_MORPH_WECOM_BOT_ID` and `MISTER_MORPH_WECOM_BOT_SECRET` variables.
3. Enable **Run in Console** and save. The channel reports subscription and
   pairing status. After a credential rejection or displacement, correct the
   credentials or close the competing connection before choosing **Reconnect**.
4. Choose one of the modes below. Without an explicit opt-in, pairing stays
   locked. Create a code and send the exact `/pair <code>` command as private
   standalone text within five minutes. Verify the bot, organization (if shown)
   and user ID in the signed-in Console before confirming. If no organization
   is supplied the identity is scoped to this dedicated bot, not the company.
   Restrict its visibility to the owner. Never share codes or rely on forwarded
   text to establish identity. Group, quoted and media callbacks cannot pair.
5. Disable the channel to stop new writes and actions. Revoke pairing to lose
   the binding and its private conversation history. Replacing either
   credential revokes the old binding. Pair again and explicitly retarget jobs
   after replacement.

The runtime keeps up to eight visible turns for 24 hours and admits each fresh
message once. It adds the assistant turn after WeCom acknowledges the final.
Console status distinguishes provider acceptance from an uncertain write.
The Console can stop an individual task or clear the binding's recent turns.
An uncertain part is held for late acknowledgment or one confirmed proactive
resend within its original window. A notification or acknowledgment can arrive
after the associated task is stopped, if the wire write already began.

## Private chat with confirmation (no timestamp attestation)

For a dedicated robot without reliable `create_time`, enable **Private chat
with confirmation** (`wecom.confirmed_chat`, default false), save, and wait
for the active **Chat only** status before pairing. Leave
`wecom.freshness_verified` false. Confirmed chat takes precedence if both flags
are set. Changing modes revokes pairing and clears history and pending work;
returning to a timestamp-based build also requires fresh pairing.

1. Send private, unquoted text, for example `How does a rainbow form?`.
2. Expect a passive reply containing `/confirm <code>`. Only if you initiated
   it, send `/confirm <code> How does a rainbow form?` as one plain message.
   Use one space after the code and repeat your original text exactly, within
   60 seconds. Never confirm an unexpected prompt. There is only one outstanding
   request. Wait for its prompt before starting another one. Another question
   can replace it after one second. Messages sent while a reply is running are
   not queued. A bare `Confirm` is not a confirmation. Use Console controls for clearing history or revoking pairing.
3. The confirmed question and recent chat turns (up to 32 KiB total) go to the configured model.
   Only a prompt response to the **confirmation** callback is possible. The
   existing local five-second cutoff applies. A slow answer can time out; check
   status in the Console. There is no proactive fallback, retry or later send.

An unseen delayed message can cause a prompt, never inference on its own.
A random 128-bit code authenticates the exact bytes of one question (up to
8192 bytes) using HMAC. The pending proof is in memory only and bound to the
connection and binding epoch. The unconfirmed text, prompt and code are not
saved to the chat store. Confirmation must come from the same private identity
on a new callback. A quoted message, slash command, invalid timestamp or wrong
proof cannot enter the task queue. Present timestamps are also checked against
the binding and the five-minute window; none skip confirmation. An absent or
null time is never replaced by local receipt time. Seven-day keyed message-ID
receipts survive restart and revocation. The chat path stops accepting more at
8192 live receipts rather than evicting one. Even after a receipt expires a
replay needs a new confirmation. A disconnect, restart, clear, disable, re-pair
or change of credentials invalidates a pending code.

This is a text-only model call, not the tool loop. No workspace reads, host
operations, Guard approvals, peer calls, reminders, heartbeats or live sends.
Confirmation authorizes a chat turn, **not** a computer action. Before live
use, test private recipient identity, code round-trip and passive reply timing
in the intended tenant. Do not assume delivery from a successful local test.

## Owner tasks with confirmation (separate, default-off pilot)

Use a dedicated owner-only robot, signed-in Console, Guard and redaction.
Turn off chat-only (it wins if both are on) and enable `wecom.confirmed_owner`.
Changing modes requires new pairing. This never sets `freshness_verified`.
Verify the private bot and user in the signed-in Console. Keep group access off.

Before pairing, compare the signed-in **WeCom** status with the intended
policy. Switching modes does **not** reset older grants. The panel shows the
resolved folder for file reads, whether commands can be proposed, the allowed
peer names and the delayed reply setting. These are the tools offered for a
confirmed request, not proof of delivery or current peer availability. The
status is read-only. Unknown permissions block pairing; check the configured
folder, Guard and redaction and refresh. You can still revoke a binding.

For a first private round trip, leave `wecom.owner_workspace` empty,
`wecom.verified_proactive_limit` zero, `wecom.host_actions` and `wecom.heartbeat`
off, `wecom.allowed_peers` empty, and both `wecom.confirmed_chat` and
`wecom.freshness_verified` off. Verify these settings directly as well as in
the panel. **A five-second reply budget alone does not disable file reads.**

Every task, even a timestamped one, requires the same exact-text 60-second
challenge described above. The prompt warns that tools may run. Never confirm
an unexpected request. Only the current request goes to the engine, not earlier
turns. One request may be in progress, including waiting for approval or a peer.
Cancel in the Console. Disconnect or restart invalidates authority for further
work; it cannot undo an action or message already started. A finished reply may
still be in the delivery outbox. No incoming slash-command approvals, recurring
jobs, heartbeat or unrelated sends are authorized by this mode.

- The global workspace and topic attachments are **not** inherited. File access
  requires an administrator-configured `wecom.owner_workspace`: an existing,
  absolute dedicated folder separate from the private state and cache. Use only
  non-sensitive test files at first. Unset means no workspace or command tools.
- Keep `wecom.verified_proactive_limit` at zero until delivery to the exact
  private recipient, size and inactivity behavior have been independently
  verified. Zero means a five-second passive reply budget, no shell or peers.
  Verified delayed delivery allows a one-hour task budget and a 45-minute peer
  deadline; it does not enable other permissions by itself.
- Approved foreground Bash also requires `wecom.host_actions`, Bash, Guard and
  Guard approvals enabled. Inspect the directory and exact command in Morph
  before approving. **A working directory is not a shell sandbox**. The command
  runs with the host account's access. No elevation, path aliases, automatic
  rewriting, background option or additional command parameters are offered.
- For an explicitly allowlisted reviewer, send `@Name exact question` and
  confirm that entire line. Only the question after the name may be forwarded;
  a mention, model-generated replacement, or redaction mismatch is not enough.
  Treat replies as untrusted. Do not include credentials or private data.

Before live owner access: independent review, explicit deployment approval,
private pairing, benign read and delivery checks, then separate permission and
command approval tests. A simulated success is not a tenant verification.

## Hands-free chat and Mac shortcuts (experimental, default off)

Use only with a dedicated private robot after independent review and explicit
approval. This mode never approves a tool call. See the separate, authenticated
persistent Console access below for full owner tasks instead of shortcuts.

**Before you pair:** a private message without a send time can arrive late and
reach the AI model even if sent **before pairing**. This alone does not grant a
Mac action. With separate persistent Console access it **can trigger actions**.
If that is unacceptable, leave hands-free off and use confirmed chat instead.
Check the displayed identity and effective access. Only if you accept this risk,
turn on **I accept this risk for this pairing** and confirm the pairing. Saving
the mode alone does not authorize chat. Consent lasts for that pairing, not
for one message. Re-pairing requires a new choice. Hands-free pairings made
before this check are invalidated on startup; other modes are unaffected.

There are three levels, plus a separate opt-in for public releases and Chrome below:

1. **Private text.** In Settings → Channels → WeCom, turn off chat-only, turn
   on owner tasks and **Hands-free chat and Mac shortcuts** (`wecom.hands_free`). By
   default only single-turn private chat and static responses work. The model
   has no tools or history. Ordinary chat cannot start an action. The paired
   bot, organization and user must match. No group messages, quotes, slash
   commands, agents, shell, schedules or proactive delivery.
2. **Mac actions.** Leave `wecom.hands_free_time_verified` off unless a
   deployment operator has verified the provider authenticates the **original**
   `create_time` (Unix seconds), identity and replay behavior, including across
   reconnects and retries. This is a local attestation, not a setting in the
   panel. Neither the legacy `freshness_verified` flag nor the mere presence of
   a timestamp is sufficient. Do not attest on a tenant with unreliable times.
   Every action, including disk space and file listings, requires a send time
   strictly after pairing **and** the current connection, no later than receipt,
   and less than five seconds old at admission and at start. A missing or null
   time never grants a Mac action. Requests in the same second as pairing or
   reconnect can be rejected. There is no fallback to approval or a model for
   a denied shortcut.
3. **Shared text only.** Also requires **Preview explicitly shared text**
   (`wecom.hands_free_files`) and a local `wecom.hands_free_text_shares` list.
   By default nothing is shared, including filenames. Select non-sensitive,
   reviewed versions individually, from any supported folder under the Mac
   user's home. Never share financial, medical or other private material.
   The paired account and WeCom can retain every published name and version.
   Inspect the list locally before pairing. Neither a filename filter nor
   Guard redaction can decide whether a document is safe to share.

Use a YAML sequence of quoted strings, each containing the SHA-256 of the
reviewed bytes (64 hexadecimal characters), two spaces and the exact `~/` path.
For example, this entry matches only the five bytes `hello` with no newline:

```yaml
wecom:
  hands_free_text_shares:
    - "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824  ~/Documents/note.txt"
```

Merge into the existing `wecom` section. No folders, wildcard grants or more
than 64 entries. Malformed or duplicate entries disable sharing. Listings show
only configured names, not a live directory; listed names remain visible if a
file is removed. `check` and `read` require the exact shared bytes. Editing or
replacing them does not share new contents. Small UTF-8 text only (8 KiB max;
`txt`, `md`, `markdown`, `csv`, `tsv`, `rst`, `srt`, `text`). No hidden paths,
Library, known credential names, Morph state/cache, links, executables, cloud
placeholders or device crossings. The model, chat history and durable outbox
never receive shortcut results. macOS privacy controls still apply.

Revoke pairing **before** editing local grants; an already running process
uses a snapshot. Restart, verify effective access and pair again. Changing
effective levels or the shared versions invalidates the previous pairing and
clears history on initialization. The old tool grants are ignored, not erased:
review them before switching back. Keep Guard and redaction on. To stop access
immediately, revoke pairing in the Console.

Send one standalone message at a time. Examples:

- `mac help`, `disk space`, `uptime`, `open Calculator`, `open Calendar`.
- `open Taobao 123456789012` or `open https://item.taobao.com/item.htm?id=123456789012`.
  Only digits enter the HTTPS item URL. Chrome uses the browser session;
  the site may redirect. Opening an app can expose the Mac screen. No purchase.
- `list ~/`, `list ~/Documents`, `check ~/Documents/note.txt`, `read ~/Documents/note.txt`.
  `open ~/Documents/note.txt` previews text, never launches a viewer.

Undated IDs keep keyed receipts across restart and re-pairing; the store fails
closed at 8,192 live receipts. Other receipts keep their existing expiry. One
passive reply is attempted on the same connection. For hands-free chat and
public release questions the managed runtime uses `llm.request_timeout` at
startup (up to 900 seconds, also the ceiling for a zero provider timeout).
It allows five more seconds for output checks, any remaining public read and
sending. Only one request runs at a time. A disconnect, stop or revocation
cancels the work; no retry, proactive send or durable transcript is added. Mac actions,
file previews, Chrome and callback admission retain their five-second limits.
A slow model or macOS privacy prompt can time out. `reply_pending` means the reply
is waiting to be sent. `sent_unverified` means a socket write succeeded, not
that WeCom accepted it or the user received it. Do not blindly repeat actions.

## Optional shared memory (private owner only, off by default)

The limits below describe limited chat, not persistent Console access.

In a signed-in Console, go to **Settings → Channels → WeCom**. With hands-free
chat connected and memories enabled, check the bot, organization and user under
**Share memory with this private chat**. Switch this on only for your own account.
This is a separate decision for the displayed pairing. It does not require a new
pairing code, grant tools, or change an action deadline. Old clients cannot grant
it. Do not enable it for a shared account: **even a delayed, undated message
from before pairing can prompt an answer based on private information.**

- Ordinary chat can send recent exchanges and selected saved facts to the model.
  Only the current question selects saved context: at most eight ranked
  owner or general entries (8 KiB of JSON), never a default list of rules.
  Recent replies and changelogs cannot select additional entries. The runtime
  does not read other chats, contacts or the journal. It does not write,
  edit or delete saved facts. The database is opened read-only per question;
  missing or unavailable memory does not block chat. Updated saved facts take
  priority and answers based on an older snapshot are omitted.
- Replies are checked against the selected descriptions and bodies before
  delivery or retention. A copied passage or list of values is refused; short
  answers like a time zone can still be given. This does **not** prevent
  paraphrase or guarantee confidentiality. Use only a trusted chat and model.
- Up to eight exchanges (24 KiB total, last 24 hours) are eligible on this live
  connection. Only successful socket writes qualify. No Mac/file output, pairing
  challenges or confirmations enter history. Clear, disconnect, restart, unpair
  or switching off discards recent context. Switching off cancels an outstanding
  memory reply; it cannot recall data already sent. Consent is separate from the
  pairing file; a missing, stale or invalid consent record means off. Changing
  the pairing, disabling the channel or disabling memories requires new consent.
  Revocation removes the separate consent file: restoring the old pairing and
  revision alone does not restore access. Do not restore the consent file.
- With web consent, Morph can keep the changelog from the same public listing
  read as the reported version, and summarize it for “What changed?” No second
  address is fetched. Raw changelogs and saved entries are not sent in the
  same model request. Treat changelogs and replies as untrusted. If notes are
  unavailable, use the release link. The model cannot select a URL, launch a
  program, or authorize a new lookup based on the transcript or saved facts.

## Persistent full Console access (macOS, paired private owner only, off by default)

**Anyone controlling the paired account can act as the Console owner without a
WeCom confirmation.** Even a delayed first delivery without a send time, including
one sent **before pairing or enabling access**, can trigger real actions. Duplicate
protection does not prove when a never-seen message was sent. Use only on a
private, trusted account. WeCom and the model provider may see private information.

1. In a signed-in Morph Console with Guard, redaction, hands-free chat and
   shared memory enabled, open **Settings → Channels → WeCom**. Check the
   displayed bot, organization scope and user. Read the warning and turn on
   **Keep full access to Morph on**. This switch saves immediately. Pairing,
   sharing memory, an old client or a message cannot grant this permission.
2. Send private standalone text, including follow-ups, without a command or
   second message. These are normal owner tasks, not shortcuts. Morph can read
   other topics, use skills, change files and memories, run commands, publish
   posts and create recurring jobs within the normal Console policies. Required
   approvals still happen in Morph. Do not send passwords. No slash commands,
   groups, media, quoted messages or approval answers enter this route.
3. Open **WeCom · Private chat** in Morph for the saved conversation, approval cards,
   questions and files. Only a checked final text reply goes back to the
   original callback. **Wait for the reply before the next request.** A second
   message while busy is not queued. If a reply is missing, check the task in
   Morph before repeating an action. No automatic retry or proactive resend.
4. Access and the dedicated topic survive network interruptions, reconnects
   and normal Morph restarts. Disconnect cancels outstanding work, not the
   authorization. No execution grant, approval or pending reply is restored.
   **Clear conversation** starts a new topic, not a revocation or deletion of
   a saved Morph topic. Turn off full access (also available while reconnecting)
   before turning off shared memory, or revoke pairing. Neither action undoes
   completed changes or removes scheduled jobs. Manage those separately in Morph.

The protected consent record authenticates the exact installation, bot credentials,
paired identity, binding, memory choice, topic, grant time and state revision.
Changing bot credentials or pairing cannot transfer authorization. Disabling the
channel revokes access. Clearing the Console password or disabling Guard or
redaction pauses full access at save time, even if the reload fails. The old
runtime cannot reconnect, start more work, resume an approval or send a pending
reply. The switch stays on, marked **paused**, and can still be turned off in a
signed-in Console. Once the protections are active and a fresh runtime loads,
only the same verified pairing can resume, with the same topic and no replay.
If Morph started without authentication, setting a password requires a process
restart before full access can resume. A missing, stale,
corrupt or unverifiable record fails closed. Do not restore consent files from a
backup. A downgrade to a version unaware of this permission cannot use it.

A keyed message receipt is committed before dispatch; direct receipts are
non-expiring and count toward the existing 8,192 live-receipt limit. The store
refuses new work rather than removing replay protection. If supplied, send time
must be after pairing and authorization, no later than receipt and less than
five seconds old at admission and start. For missing times, the five-second
local handoff budget is **not** proof of freshness and does not change the
Mac shortcut attestation. The Console model timeout is unchanged; the task
limit is the shorter of the Console limit and one hour.

The runtime logs access decisions, restoration, task admission and the mapping
to Console task IDs. The new audit events do not copy message content, raw
provider IDs, credentials or consent tokens. Inspect the corresponding Console
task for tool outcomes. A reply-ready event does not prove delivery or success.

## Optional public releases and confirmed Chrome opens (macOS, default off)

`wecom.web_shortcuts` requires hands-free owner mode. Turn it off before or
when leaving that mode. Changing this option revokes the binding, history and
pending work. Pair again with the updated Console and check the identity.
Review and accept the undated chat and web warnings **separately**. Changing
identity or permissions resets both switches. Old clients cannot grant web
access. Keep Guard and redaction on. This
option never grants a shell, file access, timestamps, peers or delayed sends.

Ask in your own words. The short commands below still work, but are optional.

- “Check Morph Repository for the latest release” checks the public
  `quailyquaily/mistermorph` releases page. “Check it again”
  rechecks the same repository. Only the last repository identifier is used,
  for one turn within 60 seconds of the first question on the same live pairing,
  after a successful reply write. The lookup classifier gets no transcript. Clear, unpair,
  disconnect or another turn invalidates this context. `morph release` is the short form. Forks and other repositories are not lookup targets.
- Clear version checks skip the model. A separate tool-free call may classify
  indirect requests before a contextual answer, within the same time budget.
  It cannot supply a URL, change the repository, open a page or run a command.
  Asking about a fork may prompt a clarification. Chat and
  release requests reserve time for a short error reply if the service is slow;
  the public GET also respects `tools.url_fetch.timeout`. The WeCom
  [long-connection API](https://developer.work.weixin.qq.com/document/path/101463)
  permits an ordinary reply within 24 hours of the callback. The ten-minute
  stream refresh limit starts at the first frame. We send just one already
  finished frame using the original request ID, not a progress stream.
  **An undated message from before pairing
  can cause this public GET.** GitHub sees the request, including the source IP,
  not your chat or browser login. Only a fixed public URL is used. The Guard
  network policy and enabled URL fetch tool must permit the request. When a proxy
  is selected, the check requires Guard to allow it and to permit proxy-resolved
  hostnames. If private-IP checks are required, the proxy path is refused, never
  retried directly. Direct connections always check addresses. No redirects or credentials. Only with memory consent may a bounded
  changelog excerpt go to the chat model. A slow or unrecognized listing
  yields a link rather than a guessed version. The passive time limit still applies.
- “Could you open the Morph repository in Chrome?” and “帮我打开 Morph 发布页”
  propose a fixed page, as do these shortcuts: `open github`, `open morph repo`,
  `open morph releases`, `open morph issues`,
  `open morph prs`, `open morph commits`. The prompt names a fixed
  HTTPS page in the Mac's regular Google Chrome. This can expose a signed-in page on the
  screen and the site can redirect. No tab inspection, clicking or scripts.
  Verify the destination and only if you initiated the action, send the complete
  `/confirm … open …` line from the private prompt within 60 seconds. A prompt
  can be delayed; ignore unexpected prompts. Never forward the code. A different
  message can invalidate a prompt. The one-use proof is tied to the same private
  identity, connection, pairing and exact command shown in the prompt. Disconnecting or clearing the
  conversation invalidates it. No automatic retries. A successful launch request
  does not guarantee a visible page. Check the Mac before repeating.

This is a separate, challenge-only Chrome path, not a fallback for denied
Mac shortcuts. The original timestamp requirements for all `StartShortcut`
operations, including Taobao and file previews, remain unchanged. Test with
an owner-only robot and get independent review and deployment approval first.

## Controlled pilot features (verified timestamps only)

Leaving confirmed chat off does **not** enable pilot features. Only set
`wecom.freshness_verified` after an authorized deployment validates authenticated
send time, bot-scoped identity and replay behavior. Missing timestamps still
fail closed on that path. Verify forwarded-text behavior in the tenant as well.

Keep `wecom.verified_proactive_limit` at zero until the intended tenant has
verified private proactive delivery, the Markdown byte limit and receipt
after inactivity. With the limit unset, the runtime only attempts prompt
passive finals using the original callback. The local passive cutoff is five
seconds. The SDK does not establish the tenant's callback lifetime.

- To consult a peer, list exact `NAME=INSTANCE_ID` entries in
  `wecom.allowed_peers` and explicitly name the reviewer in the request. The
  existing Agent Link connection carries the question. An authenticated reply
  is saved before acceptance and only the continuation worker synthesizes the
  final. Unverified peer data is labeled. The peer cutoff is 45 minutes,
  within the 60-minute task budget.
- Workspace reads use the configured workspace. The optional
  `wecom.host_actions` setting offers foreground Bash only when Bash and
  Guard approvals are enabled and proactive delivery is available. Review the
  exact displayed action in the authenticated Console. An interrupted run or
  approval is held as interrupted after restart.
- In the WeCom settings panel, select an existing job by ID and explicitly
  attach the currently displayed destination. The job's saved content is the
  reminder text. The scheduler and run-now reserve separate occurrences.
  One-time cleanup follows the durable completion commit. Use the TODO editor
  to remove a target. Re-pairing does not move a job.
- Enable `wecom.heartbeat` to send summaries from the existing Console
  heartbeat. Its authorization is captured before the heartbeat runs. For a
  direct text via `contacts_send`, include both exact references displayed in
  WeCom settings in the authenticated owner's Console chat request. An
  unscoped live send or a file send cannot use the channel.

## Protocol evidence and release checks

The pinned reference is `@wecom/aibot-node-sdk` 1.0.6. Its integrity value and
the synthetic callback, subscription, acknowledgment, passive and proactive
fixtures are in `internal/wecom/testdata/sdk-1.0.6.json`. The SDK identifies
`from.userid` as the private proactive recipient and describes a finished
passive stream frame. The command can be absent in an acknowledgment.
The published [1.0.6](https://www.npmjs.com/package/@wecom/aibot-node-sdk/v/1.0.6)
and [1.0.7](https://www.npmjs.com/package/@wecom/aibot-node-sdk/v/1.0.7) packages
both document `BaseMessage.create_time` as optional, unlike the event timestamp.
A sender field and an event timestamp do not establish that WeCom authenticates
the original sender and send time on retries and reconnects. An enter-chat event
cannot establish a message's organization.

Keep the time attestation off and shares empty. Before any live hands-free use,
obtain independent provider evidence and authorized test-tenant observations:
compare the bot, user, organization scope, message ID and original send time on
first delivery, retry and reconnect, including a delayed pre-pairing message.
Use non-sensitive fixtures and retain no raw IDs, message bodies or credentials.
An omitted, rewritten or unverifiable time is not evidence. Local simulations
cannot satisfy this check. Only after separate authorization, test pairing,
revocation and re-pairing with a harmless message; verify a denied stale action
and a single fresh `uptime` request in the test deployment before rollout.

Before enabling an authorized tenant pilot, restrict robot visibility to a
dedicated test audience. Record sanitized evidence for private identity and
replay behavior across re-pairing, exact approval of one harmless action,
Unicode byte boundaries, callback lifetime, quotas and throttling,
reconnection and displacement, revocation, a scheduled reminder, and a
30-minute peer consultation with the client closed. Check actual private
receipt after both that consultation and longer inactivity. Record what
permissions the tenant needed. Keep prospective provider error codes terminal
until evidence establishes which are explicit transient non-acceptances.

The isolated build verifies protocol and selected runtime transitions with
synthetic inputs. The full pilot and acceptance race matrix still require
verification. A delivery result represents provider acknowledgment.
