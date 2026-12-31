---
title: Plugin Host API
description: Access settings, storage, HTTP and topic operations from embedded JavaScript.
---

# Plugin Host API

The runtime passes `host` to your module's exported functions. Use the [TypeScript declaration](/schema/morph-plugin-host.d.ts) for the complete signatures and return types. The embedded runtime has timers and a console. Browser APIs and Node.js modules are unavailable.

| Member | Use |
|---|---|
| `host.config` | Read owner settings and defaults. Values can include plaintext secrets. |
| `host.fetch(url, init)` | Make an HTTP request. Check `response.ok` even when the promise resolves. |
| `host.storage` | Read, set, delete and list plugin data. |
| `host.canvas` | Read or replace [Canvas state](./reference/canvas). |
| `host.topics` | [Create topics and send work](./reference/orchestration) with orchestration enabled. |
| `host.crypto` | Use runtime-provided signing, hashing and encryption helpers. |
| `host.sleep(ms)` | Pause asynchronous work. |

## Store a per-session preference

Download the declaration beside your JavaScript file for editor type checking. Use a session key for data that should stay within a conversation.

```js
// @ts-check
/** @param {import("./morph-plugin-host").Host} host
 *  @param {string} sessionID
 *  @param {string} format
 */
async function setFormat(host, sessionID, format) {
  if (!sessionID) throw new Error("Missing session ID")
  const key = "format:" + sessionID
  await host.storage.set(key, format)
  return host.storage.get(key)
}
```

Keep credentials out of logs, tool results and Canvas state. A channel module also receives [delivery helpers](/schema/morph-plugin-channel.d.ts). See [Schemas and downloads](/developers/schemas) for each module's starter file.
