---
title: Runtime authentication
description: Set the runtime token and choose the correct API base URL.
---

# Runtime authentication

Console exposes its external API when `server.auth_token` is set. Supply a random secret through the environment. The following Bash example reads it without echoing it or placing the value in command history.

```bash
read -rs -p 'Runtime token: ' MISTER_MORPH_SERVER_AUTH_TOKEN
export MISTER_MORPH_SERVER_AUTH_TOKEN
morph console
```

Use a second terminal with the same environment variable for client requests.

```bash
curl -fsS http://127.0.0.1:9080/runtime/commands \
  -H "Authorization: Bearer $MISTER_MORPH_SERVER_AUTH_TOKEN"
```

## URLs and credentials

| Client | Base URL | Credential |
|---|---|---|
| External task client | `<console.base_path>/runtime` | Runtime bearer token |
| Console frontend | `<console.base_path>/api` | Console session |
| Embedded Go runtime | URL configured by the host | Token set by the host |

Keep the runtime token on a trusted server. Use HTTPS and WSS for remote connections. Browser code should call your own backend so it never receives this token.

## Troubleshooting

- **401** — check the bearer header and token used by the target runtime.
- **404** — check the Console base path, token configuration and endpoint availability. Some operations require Console.
- **405 or 503** — check the HTTP method and whether the runtime provides that capability.

[Submit a task](./start) · [Expose a Go runtime](/guide/connect-console)
