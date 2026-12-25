# Mem0

Keeps the agent's memories in [Mem0](https://mem0.ai), through its hosted API. It is a [memory plugin](../../docs/plugins.md#a-plugin-that-keeps-the-memories): one JavaScript module, `memory.js`, that the agent runs itself. Nothing else needs to be installed.

- **Before each answer** the message is searched in Mem0 and what is found is given to the agent with it. This also happens for a message sent while the agent is working.
- **After each answer** the whole exchange (the message, anything sent while the agent worked, and the final reply) is sent to Mem0, in the background. Mem0 picks what to keep, guided by the **What to remember** setting.
- **On purpose**: the agent saves, searches and deletes with `memory_save`, `memory_search` and `memory_forget`. A fact it saves is stored as written.
- **Apart per audience**: the owner, each contact and each group have their own Mem0 user ID (`owner`, `contact-<id>`, `group-<key>`). The agent's runtime sets it on every call; the model cannot name another. A memory is deleted only after Mem0 confirms it belongs to that user.

## Set up

```bash
morph plugins install ./plugins/mem0
morph plugins config mem0 set api_key=<your Mem0 API key>
```

Without the key the plugin does not start, and the agent keeps its built-in memories.

## Settings

| Key | Default | What it does |
| --- | --- | --- |
| `api_key` | | Mem0 API key. Required. |
| `recall` | on | Search Mem0 before answering. |
| `capture` | on | Send each exchange to Mem0. |
| `instructions` | rules like the built-in memory's | Tells Mem0 what to keep from an exchange. Empty: Mem0's own judgment. |
| `top_k` | 5 | Memories recalled per message. |
| `namespace` | | Put before every user ID; set it when several agents share a Mem0 project. |
| `base_url` | `https://api.mem0.ai` | The hosted API's address. |

## What it does not do

- Only one memory plugin keeps the memories at a time: the first by name of those switched on.
- While it is on, the built-in [memories](../../docs/memories.md) are not read or written in the runs it serves; nothing in them is deleted. The journal stays searchable.
- Deleting a contact in the Console does not delete that person's memories here.
- The awareness jobs do not use it.
- The self-hosted open-source Mem0 server has other paths and sign-in, and is not supported.
- Not yet run against Mem0's live service: it is tested against a stand-in for the API, written from Mem0's API reference.
