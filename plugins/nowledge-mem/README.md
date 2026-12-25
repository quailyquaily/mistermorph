# Nowledge Mem

Keeps the owner's memories in their [Nowledge Mem](https://mem.nowledge.co), through Mem's local HTTP API. It is a [memory plugin](../../docs/plugins.md#a-plugin-that-keeps-the-memories): one JavaScript module, `memory.js`, that the agent runs itself.

- **Before each answer** the message is searched in Mem and what is found is given to the agent with it. This also happens for a message sent while the agent is working.
- **After each answer** the exchange (the message, anything sent while the agent worked, and the final reply) is added to a thread in Mem, in the background: one thread per conversation, named `mistermorph-<conversation>` (a character other than a letter, a digit or `-` is written as `_` and its bytes in hex, so `console:t1` is `console_3At1`). Distill a thread into memories in Mem itself.
- **On purpose**: the agent saves, searches and deletes with `memory_save`, `memory_search` and `memory_forget`.
- **For the owner only**: Mem is one person's memory and keeps nobody's memories apart from anybody else's. The plugin serves your own conversations; for a contact or a group the agent keeps its built-in memories.

## Set up

Have Nowledge Mem running on the agent's machine, then:

```bash
morph plugins install ./plugins/nowledge-mem
```

For a Mem on another machine, turn on Access Anywhere there and set its address and key:

```bash
morph plugins config nowledge-mem set api_url=https://mem.example.com api_key=nmem_...
```

## Settings

| Key | Default | What it does |
| --- | --- | --- |
| `recall` | on | Search Mem before answering. |
| `capture` | on | Save each conversation to Mem as a thread. |
| `top_k` | 5 | Memories recalled per message. |
| `api_url` | `http://127.0.0.1:14242` | Mem's address. |
| `api_key` | | Mem's API key, for a Mem on another machine. |

## What it does not do

- Only one memory plugin keeps the memories at a time: the first by name of those switched on.
- While it is on, the built-in [memories](../../docs/memories.md) are not read or written in the runs it serves; nothing in them is deleted. The journal stays searchable.
- Deleting a contact in the Console does not delete that person's memories here.
- The awareness jobs do not use it.
- Not yet run against a live Mem: it is tested against a stand-in for Mem's API, written from the requests the `nmem` 0.6.14 command sends.
