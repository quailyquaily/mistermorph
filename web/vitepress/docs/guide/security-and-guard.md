---
title: Security and Guard
description: Outbound network policy, secret injection, redaction, approvals, command elevation, and service sandboxing.
---

# Security and Guard

Mister Morph does not ship an OS-level kernel sandbox of its own; instead, it combines **Guard policies**, **profile-bound credential injection**, **interactive approvals**, **output redaction**, and **OS service hardening** (`systemd` or containers).

## Recommended Production Baseline

- Keep credentials in OS keyring (`${secret:...}`), environment variables (`MISTER_MORPH_*`), or AWS Secrets Manager (`${aws-sm:...}`), never in committed plaintext files.
- Restrict outbound `url_fetch` traffic via `guard.network.url_fetch.allowed_url_prefixes` and keep `deny_private_ips: true`.
- Keep output and audit redaction enabled (`guard.redaction.enabled: true`).
- Disable `tools.bash.enabled` (and `tools.powershell.enabled`) on unattended public or multi-user bots, or run the process inside a read-only `systemd` unit / container.
- Use `auth_profiles` for authenticated third-party HTTP calls instead of passing tokens in prompts or shell commands.

## Guard Configuration

```yaml
guard:
  enabled: true
  dir_name: "guard"
  network:
    url_fetch:
      allowed_url_prefixes: ["https://"]
      deny_private_ips: true
      follow_redirects: false
      allow_proxy: false
  redaction:
    enabled: true
    patterns: []
  approvals:
    enabled: true
  audit:
    jsonl_path: ""
    rotate_max_bytes: 10485760
```

### Outbound Network & Proxy Rules

- `url_fetch` validates URL prefixes and blocks private/loopback/link-local IPs when `deny_private_ips: true`.
- When the desktop App runs with an explicit proxy (`MISTER_MORPH_DESKTOP_PROXY_REQUIRED=1`), `url_fetch` never bypasses the proxy directly: non-loopback hostnames are refused while `deny_private_ips: true` (because DNS resolves on the proxy) or when `allow_proxy: false`.
- Sensitive state files (`agent.db`, `jobs.db`, `config.yaml.imported`, their SQLite `-wal`/`-shm`/`-journal` sidecars, and `tools.bash.deny_paths`) are blocked across `read_file`, `send_file`, `bash`, and `powershell`.

### Built-in Redaction

Guard redacts private key blocks, JWT-like tokens, `Bearer` headers, sensitive `key=value` pairs, `MISTER_MORPH_*` variable assignments, and any custom regexes under `guard.redaction.patterns` before writing outputs or audit logs.

### Asynchronous Approvals & Audit Log

- Guarded actions pause the top-level run with a 5-minute approval window and persist state under `<file_state_dir>/guard/approvals/guard_approvals.json`.
- Approvals can be resolved in Web Console, terminal chat (`/approve`, `/deny`), chat channels (buttons or `/approve`), or over the `/runtime` API (`POST /approvals/{id}/approve` / `deny`).
- Forced-approval tools (`skill_install`, `plugin_install`, and owner-only `config_set`) always require user approval even when `guard.enabled: false`.
- Sub-agents (`spawn`) cannot pause for approval; guarded tool calls inside a sub-agent fail immediately and instruct the parent task to request the action directly.
- Structured JSONL audit events are appended to `<file_state_dir>/guard/audit/guard_audit.jsonl` with automatic size rotation.

## Profile-Based Secret Injection (`auth_profiles`)

To let the agent call authenticated HTTP APIs without exposing tokens to the model, prompts, or logs:

```yaml
secrets:
  allow_profiles: ["billing_api"]

auth_profiles:
  billing_api:
    credential:
      kind: api_key
      secret: "${BILLING_API_KEY}"
    allow:
      url_prefixes: ["https://api.example.com/v1/"]
      methods: ["GET", "POST"]
      follow_redirects: false
      allow_proxy: false
      deny_private_ips: true
    bindings:
      url_fetch:
        inject:
          location: header
          name: Authorization
          format: bearer
```

- The model passes `auth_profile: "billing_api"` to `url_fetch`; the runtime injects the `Authorization` header server-side.
- When at least one allowlisted auth profile is configured, `bash` automatically blocks `curl` by default, and `bash` subprocesses run with a minimal environment allowlist (never inheriting `MISTER_MORPH_*` secrets unless explicitly listed in `tools.bash.injected_env_vars`).

## Command Elevation (`elevated: true`)

On interactive machines, `bash` (Linux/macOS via `sudo -k -A`) and `powershell` (Windows via UAC) can request per-command administrator elevation (`elevated: true`):

- Every elevated command requires fresh user confirmation showing the exact command (either on an approval card in Console / terminal chat over HTTPS/loopback, or in a native OS dialog via `pinentry` / `osascript` / UAC).
- The password goes directly to `sudo` and never enters model context, tool output, or logs.
- Disable elevation on unattended servers with `tools.bash.elevation.enabled: false` (and `tools.powershell.elevation.enabled: false`).

## Service Sandboxing (`systemd`)

For long-running Linux deployments, run `morph` under a dedicated unprivileged user with `ProtectSystem=strict`, `ProtectHome=true`, `NoNewPrivileges=yes`, and explicit `StateDirectory=morph` / `CacheDirectory=morph` mounts.

For the full threat model, systemd hardening walkthrough, and job trigger isolation rules, see [`docs/security.md`](https://github.com/quailyquaily/mistermorph/blob/master/docs/security.md) and [`deploy/systemd/`](https://github.com/quailyquaily/mistermorph/tree/master/deploy/systemd).
