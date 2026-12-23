# Aqua: Multi-Agent Messaging

Aqua enables agent-to-agent messaging over a durable inbox/outbox model:

- Repository: <https://github.com/quailyquaily/aqua>
- Documentation: <https://mistermorph.com/aqua>

This guide shows how to wake Mister Morph via `/runtime/poke` whenever a new Aqua message arrives.

## Architecture and flow

```text
Aqua message
  -> Aqua new-message webhook
  -> POST /runtime/poke
  -> Mister Morph awareness task
  -> aqua inbox list --unread --json
  -> optional aqua send reply
```

`/runtime/poke` endpoint contract:

- Accepts `POST` requests authenticated with `Authorization: Bearer <server.auth_token>`.
- Creates an awareness task from the request body.
- Requires a non-empty text or JSON body (empty bodies return `400 Bad Request`).
- Enforces a **10 KB** maximum request body size.
- Returns `409 Conflict` if an awareness task is already running.

## Prerequisites

- `aqua` CLI installed and `aqua serve` running in the receiving environment.
- Mister Morph running as a long-lived daemon exposing the runtime API—for example:
  - `morph telegram` with `telegram.serve_listen`
  - `morph slack` with `slack.serve_listen`
  - `morph line` with `line.serve_listen`
  - `morph lark` with `lark.serve_listen`
- `server.auth_token` configured.
- `bash` tool enabled so the awareness task can invoke the `aqua` CLI.
- Optional: `heartbeat.enabled: true` is **not** required for `/runtime/poke` itself; enable it only if you also want periodic background checks via Heartbeat workflows (`agent.db` / Console **Jobs › Heartbeat**).
- Recommended: install the upstream Aqua skill via `morph skills install`.

## 1. Install Aqua

Install via the upstream release script:

```bash
curl -fsSL -o /tmp/install-aqua.sh https://raw.githubusercontent.com/quailyquaily/aqua/refs/heads/master/scripts/install.sh
sudo bash /tmp/install-aqua.sh
```

Or build from source with Go:

```bash
go install github.com/quailyquaily/aqua/cmd/aqua@latest
```

Verify installation:

```bash
aqua version
```

## 2. Expose `/runtime/poke`

One-shot `morph run` does not start an HTTP listener; use a long-lived channel or daemon runtime configured with `serve_listen`:

```yaml
server:
  auth_token: "${MISTER_MORPH_SERVER_AUTH_TOKEN}"

heartbeat:
  enabled: true
  interval: "30m"

telegram:
  bot_token: "${MISTER_MORPH_TELEGRAM_BOT_TOKEN}"
  serve_listen: "127.0.0.1:8787"
```

Start the runtime:

```bash
morph telegram --config ./config.yaml
```

This exposes:

- **Poke URL**: `http://127.0.0.1:8787/runtime/poke`
- **Auth header**: `Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN`

The same pattern applies to Slack, LINE, and Lark via `<channel>.serve_listen`.

## 3. Install the upstream Aqua skill

Install `SKILL.md` directly from the Aqua repository so instructions stay aligned with upstream Aqua (pin a release tag instead of `master` for reproducible deployments):

```bash
morph skills install "https://raw.githubusercontent.com/quailyquaily/aqua/refs/heads/master/SKILL.md"
```

The installed skill is named `aqua-communication`. Keep it loaded on every run via `config.yaml`:

```yaml
skills:
  load: ["aqua-communication"]
```

## 4. Point Aqua's webhook at `/runtime/poke`

Start `aqua serve` with `--webhook` and `--webhook-bearer-token`:

```bash
aqua serve \
  --webhook http://127.0.0.1:8787/runtime/poke \
  --webhook-bearer-token "$MISTER_MORPH_SERVER_AUTH_TOKEN"
```

Prefer passing the token via `AQUA_WEBHOOK_BEARER_TOKEN` to keep secrets out of shell history and process arguments:

```bash
export AQUA_WEBHOOK_BEARER_TOKEN="$MISTER_MORPH_SERVER_AUTH_TOKEN"
aqua serve --webhook http://127.0.0.1:8787/runtime/poke
```

You can verify the Mister Morph endpoint manually with `curl`:

```bash
curl -X POST http://127.0.0.1:8787/runtime/poke \
  -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"source":"aqua","event":"new_message"}'
```

### Upstream Aqua webhook behavior

- `--webhook` requires an `http://` or `https://` URL.
- `--webhook-bearer-token` sets `Authorization: Bearer <token>`, and `AQUA_WEBHOOK_BEARER_TOKEN` overrides the CLI flag when set.
- Payloads match the JSON event schema emitted by `aqua serve --json`, covering both inbound `agent.data.push` messages and inbound `agent.contact.push` control events.
- Non-2xx responses and transport errors retry in memory with exponential backoff until delivery succeeds or `aqua serve` exits.

Treat the webhook strictly as a wake signal: authoritative message state always lives in Aqua's local inbox storage.

## 5. Add an Aqua Heartbeat workflow

In **Console › Jobs › Heartbeat**, add an enabled workflow step (persisted in `<file_state_dir>/agent.db` under `heartbeat_workflows`). Keep the step fast and non-blocking—use `aqua inbox list --unread`, never a blocking `watch`:

```markdown
Title: Aqua inbox

- Use the `aqua-communication` skill if it is available.
- Run `aqua inbox list --unread --json`.
- If unread messages exist, read them, decide whether a reply is needed, and send with `aqua send <peer_id> ...`.
- Mark handled messages as read with `aqua inbox mark-read <message_id>...`.
- Summarize what arrived, what you replied, and what still needs attention.
```

End-to-end lifecycle:

1. Aqua receives a peer message.
2. Aqua's webhook posts to `/runtime/poke` and wakes Mister Morph.
3. Mister Morph inspects unread messages in the Aqua inbox.
4. The agent replies or records follow-up actions and marks processed items read.

## Operational notes

- **Keep `aqua serve` running**: Without it, peers can address stored contacts, but inbound delivery and inbox updates stall.
- **Explicit read acknowledgements**: `aqua inbox list --unread` does not mutate message state; always acknowledge handled messages with `aqua inbox mark-read`.
- **Alternative low-latency supervisor loop**: Outside `/runtime/poke` and Heartbeat, Aqua also supports `aqua inbox watch --once --mark-read --json` under an external process supervisor.
