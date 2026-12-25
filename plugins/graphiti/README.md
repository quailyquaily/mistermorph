# Graphiti

Keeps the agent's memories in a [Graphiti](https://github.com/getzep/graphiti) knowledge graph that you run yourself. It is a [memory plugin](../../docs/plugins.md#a-plugin-that-keeps-the-memories): one JavaScript module, `memory.js`, that calls the tools of Graphiti's MCP server at its HTTP address.

- **Before each answer** the message is searched in the graph's facts and what is found is given to the agent with it. Facts the graph marks as no longer true are left out. This also happens for a message sent while the agent is working.
- **After each answer** the whole exchange (the message, anything sent while the agent worked, and the final reply) is added to the graph as an episode, in the background. Graphiti's model picks the entities and facts out of it.
- **On purpose**: the agent saves, searches and deletes with `memory_save`, `memory_search` and `memory_forget`. What it saves is added as a note; what it deletes is one fact.
- **Apart per audience**: the owner, each contact and each group have their own Graphiti group (`owner`, `contact-<id>`, `group-<key>`). Every call names that group; the model cannot name another, and it has none of the server's own tools. In a group ID, a character other than a letter, a digit or `-` is written as `_` and its bytes in hex (`group-tg:-100` is `group-tg_3A-100`), so two audiences never share a group.

## Set up

Start the Graphiti MCP server with its HTTP transport (its README has the steps: a FalkorDB or Neo4j database and a model key), then:

```bash
morph plugins install ./plugins/graphiti
morph plugins config graphiti set url=http://localhost:8000/mcp/
```

The Graphiti MCP server has no sign-in: anyone who can reach its address can read and clear every group. Keep it on the agent's machine or on a network you trust.

## Settings

| Key | Default | What it does |
| --- | --- | --- |
| `url` | `http://localhost:8000/mcp/` | The server's streamable HTTP address. |
| `recall` | on | Search the graph before answering. |
| `capture` | on | Add each exchange to the graph. |
| `top_k` | 5 | Facts recalled per message. |
| `namespace` | | Put before every group ID; set it when several agents share one graph. |

## What it does not do

- Only one memory plugin keeps the memories at a time: the first by name of those switched on.
- While it is on, the built-in [memories](../../docs/memories.md) are not read or written in the runs it serves; nothing in them is deleted. The journal stays searchable.
- Deleting a contact in the Console does not delete that person's memories here.
- The awareness jobs do not use it.
- Not yet run against a live Graphiti server: it is tested against a stand-in MCP server with Graphiti's tool names and arguments, read from the server's source in December 2026. The server is marked experimental and its tools may change.
