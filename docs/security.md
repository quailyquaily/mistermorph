---
title: Security
---

# Security

This guide covers three defensive layers for running MisterMorph safely:

- **Guard:** outbound URL allowlists, secret redaction, asynchronous approvals, and append-only audit logs
- **Profile-based secret handling:** server-side credential injection for outbound HTTP calls so raw secrets never enter prompts, tool parameters, or logs
- **Process isolation and filesystem sandboxing:** `systemd` hardening for long-lived services (`morph telegram`, `morph slack`, `morph line`, `morph lark`, `morph console serve`, etc.)

## Table of contents

- [Threat model](#threat-model)
- [Guard](#guard)
  - [Outbound allowlists](#outbound-allowlists)
  - [Redaction](#redaction)
  - [Async approvals and audit](#async-approvals-and-audit)
- [Secret handling (profile-based auth)](#secret-handling-profile-based-auth)
  - [Configure profiles](#configure-profiles)
  - [Tool behavior and safeguards](#tool-behavior-and-safeguards)
- [Systemd sandbox](#systemd-sandbox)
  - [Recommended deployment layout](#recommended-deployment-layout)
  - [Filesystem sandboxing](#filesystem-sandboxing)
  - [Other hardening knobs](#other-hardening-knobs)
- [Jobs: inputs, message triggers and references](#jobs-inputs-message-triggers-and-references)
- [Notes and limitations](#notes-and-limitations)

## Threat model

MisterMorph agents can:

- Make outbound HTTP(S) requests (LLM providers, `web_search`, `url_fetch`, messaging channels such as Telegram)
- Read local files (`read_file`, `SKILL.md` discovery)
- Execute local shell commands (`bash` / `powershell`, when enabled)

The primary risks to mitigate are:

- **Data exfiltration:** transmitting local files or internal network responses to external endpoints
- **Secret leakage:** exposing API keys or tokens in prompts, tool arguments, logs, or traces
- **Over-broad capabilities:** unrestricted shell execution, arbitrary network egress, or wide filesystem read/write access

## Guard

Guard is an application-level content and workflow safety layer designed to complement—not replace—OS or container sandboxing. It provides three core capabilities:

- Outbound destination allowlists (primarily for `url_fetch`)
- Automatic redaction across tool observations, published outputs, and audit summaries
- Asynchronous human approvals and an append-only JSONL audit trail

### Outbound allowlists

Guard enforces a **global allowlist** for unauthenticated `url_fetch` calls (requests without `auth_profile`):

```yaml
guard:
  enabled: true
  network:
    url_fetch:
      allowed_url_prefixes:
        - "https://api.example.com/v1/"
      deny_private_ips: true
      allow_proxy: true
      follow_redirects: false
```

- **Fail-closed unauthenticated access:** When `guard.network.url_fetch.allowed_url_prefixes` is **empty**, unauthenticated `url_fetch` requests are **blocked**.
- **Profile-scoped access:** When `url_fetch` specifies an `auth_profile`, destination restrictions come from `auth_profiles.<id>.allow.url_prefixes` (Guard still records audit events without adding a second global allowlist check).
- **`deny_private_ips` (default `true`):** Blocks literal `localhost`, `127.0.0.1`, and RFC 1918 private IP literals to reduce SSRF exposure. Guard does not resolve hostnames to IP addresses; enforce network/OS egress filtering when DNS-rebind or internal-DNS SSRF protection is required.
- **`allow_proxy` (default `true`):** Permits `url_fetch` to use the default HTTP transport's proxy—including the [macOS system fallback](configuration.md#shared-network-proxy-on-macos)—when private IP checks allow it and the active auth profile permits proxying. When `false`, the HTTP client bypasses proxies.

#### `url_fetch` when the desktop app requires an explicit proxy

When the desktop app runs with an **Explicit proxy**, it launches its bundled backend with standard proxy environment variables plus `MISTER_MORPH_DESKTOP_PROXY_REQUIRED=1`. This marker never weakens Guard or auth-profile rules (without the marker, `url_fetch` behaves as described above). With the marker set, every non-loopback request and redirect hop obeys:

- **Proxy or nothing:** `url_fetch` never strips the proxy or dials external destinations directly.
- **`allow_proxy` enforcement:** If Guard is enabled and `guard.network.url_fetch.allow_proxy` is `false`—or if the request uses an auth profile with `allow.allow_proxy: false`—the request is rejected before connecting.
- **`deny_private_ips` enforcement:** When `true`, any **hostname** destination is rejected because the proxy performs DNS resolution (preventing local verification of the resolved IP, and `url_fetch` will not resolve DNS locally to work around this). Allowed IP literals are still checked and sent through the proxy.
- **Full rule continuity:** Allowed URL prefixes, literal `localhost` / private-IP blocks, redirect rules, and auth-profile URL prefixes remain enforced on the initial request and every redirect hop.

Because both `allow_proxy: true` and `deny_private_ips: true` are defaults, **hostname `url_fetch` calls are refused by default under an explicit desktop proxy**. To allow hostname requests through the proxy, opt in explicitly:

```yaml
guard:
  network:
    url_fetch:
      deny_private_ips: false
```

Keep `allow_proxy: true`, and set `allow.allow_proxy: true` on any auth profile used with `url_fetch`.

> **Trade-off of `deny_private_ips: false`:** Disables literal `localhost`/private-IP checks and cannot prevent the upstream proxy from resolving a hostname to an internal address on the proxy's network. Keep `allowed_url_prefixes` narrow and restrict egress on the proxy itself.

**Additional desktop proxy boundaries:**

- **Backend environment exposure:** When a proxy password is configured, the backend process environment contains the proxy URL with that password. Same-user OS processes can inspect it, and MCP `stdio` servers (which inherit the backend environment) receive it.
- **Shell tools and coder CLIs:** `bash`, `powershell`, and external coder CLIs do **not** receive proxy variables or `MISTER_MORPH_DESKTOP_PROXY_REQUIRED` unless explicitly listed in `tools.bash.injected_env_vars` / `tools.powershell.injected_env_vars` (which also exposes the proxy password to those subprocesses).
- **Desktop log filtering:** The desktop shell scrubs known encodings of the proxy password from its log as defense-in-depth, though arbitrary backend output should still be treated carefully.

### Redaction

Guard scrubs secret-like patterns **before** content enters model context, published outputs, or audit logs:

- Tool observations (`ToolCallPost`)
- Final responses (`OutputPublish`)
- Audit pre-summaries (`read_file` path, `web_search` query, `url_fetch` URL, `bash` command, and `OutputPublish`)

```text
                      +----------------------+
                      |   tool pre summary   |
                      | read_file/web_search |
                      | url_fetch/bash params|
                      +----------+-----------+
                                 |
                                 v
                      +----------------------+
                      | redactAuditValue(...)|
                      +----------+-----------+
                                 |
                                 v
                            audit JSONL


tool output / final output
          |
          v
  +----------------------+
  | Guard Redactor       |
  | - private keys       |
  | - JWT-like strings   |
  | - Bearer tokens      |
  | - sensitive key=value|
  | - MISTER_MORPH_* env |
  +----------+-----------+
             |
             v
   allow_with_redaction + redacted content
             |
             +--> model context / final publish / audit
```

Built-in redactors match private key blocks, JWT-like tokens, `Bearer` credentials, sensitive `key=value` pairs, and `MISTER_MORPH_*` environment variable names and assignments (redacting both name and value, so `MISTER_MORPH_LLM_API_KEY=...` becomes `[redacted_env]=[redacted]`). Add custom regexes under `guard.redaction.patterns`.

### Async approvals and audit

#### Approval lifecycle

- **Pause & pending payload:** When an action requires approval (by default, `bash` when enabled), the run pauses and returns `final.output`:
  ```json
  { "status": "pending", "approval_request_id": "apr_...", "message": "..." }
  ```
- **Storage & retention:** Records live in `<file_state_dir>/<guard.dir_name>/approvals/guard_approvals.json`. Paused execution state is kept only while the approval is resumable; once denied, expired, or consumed by resume, only status, metadata, and the displayed tool invocation remain. Records are pruned **30 days** after expiry.
- **5-minute expiry:** Approval expiry is hard-coded to **5 minutes**. Approving after expiry marks the record `expired` and returns `approval is expired` (expired requests can still be denied).
- **Sub-agents (`spawn`):** Sub-agents never pause for Guard approval. If a sub-agent invokes a tool requiring approval, the call is blocked without creating an approval record, and the sub-agent fails with an error instructing the parent agent to invoke the tool directly.

#### Runtime management endpoints

Long-running daemons with an enabled admin listener expose these endpoints under `/runtime`, authenticated via `Authorization: Bearer <server.auth_token>`:

- **Approvals:**
  - `GET /approvals/{id}` — status and metadata (never exposes `resume_state`)
  - `POST /approvals/{id}/approve`, `POST /approvals/{id}/deny`
  - `POST /approvals/{id}/resume` — re-queues the paused task
- **Poke triggers:**
  - `POST /poke` — starts one awareness task from a plain-text body (`400 Bad Request` if empty or non-text; `413 Request Entity Too Large` above 10 KB; `409 Conflict` if an awareness task is already running).
  - `POST /poke/{job_id}` — queues one run of a job configured with a `poke` trigger. Optional body (up to 10 KB) is delivered in a dedicated block as quoted, untrusted data naming the job and poke trigger—never merged into job instructions. Returns `404 Not Found` for unknown jobs, or `409 Conflict` if the job lacks a poke trigger, is disabled, or is already queued/running.
- **Agent settings & Codex OAuth:**
  - `GET /settings/agent`, `PUT /settings/agent`, `POST /settings/agent/models`, `POST /settings/agent/test`
  - `GET /auth/codex/status`, `POST /auth/codex/refresh`, `POST /auth/codex/login/start`, `POST /auth/codex/login/poll`, `POST /auth/codex/logout` (never returns raw OAuth tokens; login sessions are short-lived and process-local to the originating runtime).

#### Audit log and journal retention

- **Audit JSONL:** Append-only structured events written to `guard.audit.jsonl_path` (default `<file_state_dir>/<guard.dir_name>/audit/guard_audit.jsonl`), rotated at `guard.audit.rotate_max_bytes`.
- **Task journal:** Accepted task and topic updates—including message text, participant IDs, and nicknames—are persisted in `<file_state_dir>/journal/journal.db`. `tasks.persistence_targets` controls projection recovery across restarts, not journal recording.

## Secret handling (profile-based auth)

Passing API keys in prompts, skill instructions, or tool header parameters risks leaking them into model context and logs. Instead, use **profile-based credential injection**:

1. Skills and tool calls reference only a symbolic profile ID (`auth_profile: "jsonbill"`).
2. The host resolves `credential.secret` at config load time (`${ENV_VAR}`, `${aws-sm:...}`, or `${secret:...}`).
3. `url_fetch` injects the credential into the outbound HTTP request server-side without logging it.

### Configure profiles

In `/opt/morph/config.yaml`:

```yaml
secrets:
  allow_profiles: ["jsonbill"]

auth_profiles:
  jsonbill:
    credential:
      kind: api_key
      secret: "${JSONBILL_API_KEY}"
    allow:
      url_prefixes: ["https://api.jsonbill.com/tasks"]
      methods: ["POST", "GET"]
      follow_redirects: false
      allow_proxy: false
      deny_private_ips: true
    bindings:
      url_fetch:
        inject:
          location: header
          name: Authorization
          format: bearer
        allow_user_headers: true
        user_header_allowlist: ["Accept", "Content-Type", "User-Agent"]
```

In `/opt/morph/morph.secrets.env` (mode `0600`):

```bash
JSONBILL_API_KEY="..."
MISTER_MORPH_LLM_API_KEY="..."
MISTER_MORPH_SERVER_AUTH_TOKEN="..."
```

### Tool behavior and safeguards

- **`url_fetch` safeguards:** Injects `auth_profile` credentials server-side, rejects sensitive headers in caller-supplied `headers`, and can stream binary responses (such as PDFs) directly to `file_cache_dir` instead of inlining bytes in LLM context.
- **`curl` block with auth profiles:** When at least one allowlisted auth profile is configured, `bash` can remain enabled for local tasks, but `curl` commands inside `bash` are rejected by default so authenticated HTTP stays on `url_fetch`.
- **Minimal `bash` environment:** Subprocesses run with a narrow built-in environment allowlist (`PATH`, locale, shell/home, temp, XDG, and SSL certificate variables) so `MISTER_MORPH_*` secrets are never inherited automatically. Expose specific variables only when needed via `tools.bash.injected_env_vars`.

#### Elevated shell commands (`elevated: true`)

Commands marked `elevated` run as root/administrator only after explicit per-command user approval showing the exact command (see [Elevated commands](tools.md#elevated-commands)):

- **Approval surface:** Approved either on an interactive card in the originating chat or via a local OS dialog (`sudo -k -A` using MisterMorph as the askpass helper on Linux/macOS; UAC on Windows).
- **Password isolation:** The agent process holds the submitted password in memory solely to hand it to `sudo`—the LLM, tool output, and logs never see it. On Linux/macOS, the password is released **only** to `sudo`'s own askpass child process (verified via Unix domain socket peer credentials to be a direct child of that `sudo` PID), blocking any other local process of the same user even if it read the helper token.
- **Transport security:** Approvals submitted from the web Console or remote `morph chat` travel over the client connection. Always access remote Consoles over **HTTPS**, an **SSH tunnel**, or a **VPN** (such as WireGuard). The web Console displays a top warning banner over plain HTTP to non-local hosts (the backend itself cannot distinguish plain HTTP behind a TLS reverse proxy or VPN).
- **Audit logging & disabling:** Logs `elevated_command_started`, `elevated_command_finished`, `elevated_command_approved`, `elevated_command_declined`, and `elevated_command_answer_rejected`. Disable elevation with `tools.bash.elevation.enabled: false` / `tools.powershell.elevation.enabled: false`—always keep it disabled on unattended headless services.

## Systemd sandbox

Long-lived runtimes benefit from a deny-by-default `systemd` unit profile that mounts the root filesystem read-only, restricts writes to declared directories, drops privilege escalation, and trims kernel surface without requiring a `chroot` image. See `deploy/systemd/mister-morph.service` for a complete reference unit.

### Recommended deployment layout

| Path | Purpose | Permissions |
| --- | --- | --- |
| `/opt/morph/morph` | Binary | Read/execute |
| `/opt/morph/config.yaml` | Configuration file | Read-only |
| `/opt/morph/skills` | Skills directory (`file_state_dir: /opt/morph`, `skills.dir_name: skills`) | Read-only (or writable if installing skills in-place) |
| `/var/lib/morph/` | Persistent state (Guard approvals, journal, tasks, contacts) | Writable (`StateDirectory=morph`) |
| `/var/cache/morph/` | Ephemeral cache (`file_cache_dir`, channel downloads, `write_file` scratch) | Writable (`CacheDirectory=morph`) |
| `/opt/morph/morph.env` | Non-secret environment config | `0640`, owned by `root` or `morph` |
| `/opt/morph/morph.secrets.env` | Secret environment variables | `0600`, owned by `root` or `morph` |

### Filesystem sandboxing

- **Read-only OS directories (`ProtectSystem=strict`):** Mounts `/usr`, `/bin`, `/etc`, and system paths read-only.
- **Hidden user homes (`ProtectHome=true`):** Masks `/home`, `/root`, and `/run/user`, blocking access to SSH keys, shell history, and dotfiles. Place required assets under `/opt/morph/...` or expose individual directories via bind mounts.
- **Explicit writable directories:** Use `StateDirectory=morph` (`/var/lib/morph`) and `CacheDirectory=morph` (`/var/cache/morph`) along with `Environment=MISTER_MORPH_FILE_CACHE_DIR=/var/cache/morph` so persistent Guard approvals and journals stay separated from disposable cache.
- **Default project workspace:** `WorkingDirectory` does **not** set the agent workspace. To provide a writable default workspace, configure both:
  ```ini
  Environment=MISTER_MORPH_WORKSPACE_DIR=/srv/morph-workspace
  ReadWritePaths=/srv/morph-workspace
  ```
- **Fine-grained project mounts:** Prefer `BindReadOnlyPaths=/some/dir:/workspace/dir` or `BindPaths=/some/dir:/workspace/dir` over relaxing `ProtectSystem` or `ProtectHome`.

### Other hardening knobs

- `NoNewPrivileges=true` — blocks privilege escalation (including setuid binaries)
- `PrivateTmp=true` — dedicated `/tmp` namespace
- `PrivateDevices=true` and `DevicePolicy=closed` — blocks `/dev` device nodes
- `ProtectProc=invisible` and `ProcSubset=pid` — hides other users' and kernel `/proc` entries
- `RestrictNamespaces=true` — blocks unprivileged namespace creation
- `MemoryDenyWriteExecute=true` — forbids `W+X` memory mappings
- `RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6` — restricts sockets to local Unix and IPv4/IPv6 networking

## Jobs: inputs, message triggers and references

### Job dependencies (`uses`)

- **Read-only input block (`internal/jobrefs`):** A job's `uses` list injects the upstream jobs' definitions and latest outputs as a single JSON block marked read-only source data. Sensitive execution settings (`bash_env`, workspace, model profile, delivery target) are never included, instructions and outputs are truncated to reference limits, and nested `[label](job:<id>)` links inside upstream text are not followed.
- **Chat-scoped read isolation:** A job that reports to a chat may read **only** upstream jobs that report to that exact same chat; referencing any other job fails the run with the same refusal error returned for an unknown job ID.
- **Downstream triggering & depth cap:** `uses` triggers the **dependent** job whenever an upstream job finishes `done` (never the reverse)—provided the dependent job is enabled—running with the dependent job's own `bash_env`, workspace, and model profile just like a scheduled run. Dependency chains are capped at **5 jobs deep**. Inline `[label](job:<id>)` links in text never trigger runs.

### Chat `message` triggers

- **Untrusted payload isolation:** Anyone able to post in a watched chat can trigger at most **one run per trigger per 60 seconds**. The message never becomes prompt instructions: it is passed alongside the job's fixed instructions in a separate block marked untrusted source data as JSON (`sender`, `time`, and `text` truncated at **4000 characters**).
- **Least-privilege warning:** Triggered runs execute with the **job's** configured tools and `bash_env`—not the sender's permissions—and bypass channel sender allowlists and group-trigger rules because the owner explicitly bound the trigger to that chat. Grant chat-triggered jobs only the tools and `bash_env` safe for any member of that chat to exercise.
- **Loop prevention:** The agent's own messages and Agent Link replies to messages sent by this agent never fire `message` triggers (so a job reporting to its watched chat will not self-loop). Messages from other bots *do* fire triggers, bounded by the 1-run-per-60-seconds rate limit.

### Job reference access control (`[label](job:<id>)`)

Job references inside run startup inputs read the target job (without starting it) under strict caller scoping:

| Input source | Caller identity & readable jobs |
| --- | --- |
| `POST /poke` (requires `server.auth_token`) | Runs as **owner** (can read any job). |
| `POST /poke/{job_id}` (requires `server.auth_token`) | Runs as the **poked job** (if chat-scoped, can read only jobs reporting to that same chat). |
| Chat `message` trigger payload | Written by any chat member: readable **only** if the referenced job reports to that same chat **and** the triggered job is permitted to read it. Any unauthorized reference fails the run (allowing a chat participant to intentionally fail at most one triggered run per minute). |
| Console task from an Agent Link late answer | Carries remote-authored text and runs with **zero job-reference privilege**: any `[label](job:<id>)` fails the task immediately without reading any job. |
| Console message sent to a topic with an active run | Rejected with HTTP `400` if it contains a job reference (preventing the reference from bypassing access checks as unvalidated steering text); accepted once the active run finishes. |

## Notes and limitations

- `systemd` directives significantly reduce attack surface, but share the host kernel; use containers or VMs when stronger isolation boundaries are required.
- Treat `bash` / `powershell` as high-risk in long-lived daemons: keep them disabled where possible, or combine Guard approvals with read-only bind mounts.
- Even with `auth_profiles`, avoid enabling arbitrary network shell binaries; rely on structured tools (`url_fetch`) with explicit prefix allowlists and fail-closed defaults.
- Guard approvals work across Console, terminal chat (`/approve`, `/deny`), and interactive messaging channels (Telegram, Discord, Mixin, WeChat, WhatsApp, Bluesky DMs, X DMs, WeCom), with durable task and topic history stored in `journal/journal.db`.
