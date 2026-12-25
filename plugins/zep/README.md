# Zep

Keeps the agent's memories in [Zep](https://www.getzep.com), through its hosted API. It is a [memory plugin](../../docs/plugins.md#a-plugin-that-keeps-the-memories): one JavaScript module, `memory.js`, that the agent runs itself. Nothing else needs to be installed.

- **Before each answer** the message is searched in the facts of Zep's knowledge graph and what is found is given to the agent with it. Facts Zep marks as no longer true are left out. This also happens for a message sent while the agent is working.
- **After each answer** the whole exchange (the message, anything sent while the agent worked, and the final reply) is sent to Zep, in the background. Zep picks the entities and facts out of it.
- **On purpose**: the agent saves, searches and deletes with `memory_save`, `memory_search` and `memory_forget`. What it saves is added to the graph as a note; what it deletes is one fact.
- **Apart per audience**: the owner, each contact and each group are each a Zep user (`owner`, `contact-<id>`, `group-<key>`) with a graph of their own. Every call names that graph in its address; the model cannot name another. A user is made in Zep the first time something is kept for it. In a user ID, a character other than a letter, a digit, `-`, `.` or `@` is written as `_` and its bytes in hex (`contact-tg:42` is `contact-tg_3A42`), so two audiences never share a user.

## Set up

```bash
morph plugins install ./plugins/zep
morph plugins config zep set api_key=<your Zep project API key>
```

Without the key the plugin does not start, and the agent keeps its built-in memories.

## Settings

| Key | Default | What it does |
| --- | --- | --- |
| `api_key` | | Zep project API key. Required. |
| `recall` | on | Search Zep before answering. |
| `capture` | on | Send each exchange to Zep. |
| `top_k` | 5 | Facts recalled per message. |
| `namespace` | | Put before every user ID; set it when several agents share a Zep project. |
| `base_url` | `https://api.getzep.com/api/v4` | The API's address. |

## What it does not do

- Only one memory plugin keeps the memories at a time: the first by name of those switched on.
- While it is on, the built-in [memories](../../docs/memories.md) are not read or written in the runs it serves; nothing in them is deleted. The journal stays searchable.
- Deleting a contact in the Console does not delete that person's memories here.
- The awareness jobs do not use it.
- Not yet run against Zep's live service: it is tested against a stand-in for the v4 API, written from Zep's API reference in December 2026.
