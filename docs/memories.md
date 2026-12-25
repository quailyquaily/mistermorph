# Memories

Memories are durable facts the agent saves intentionally because they affect future answers: a user correction ("send release notes to me by DM, not to `#eng`"), who someone is, ongoing goals, deadlines, or where resources live.

Memories are not a conversation transcript. The [journal](./configuration.md#task-journal-and-projections) records raw history and can be searched on demand; a memory distills the specific fact, why it matters, and how to apply it when the journal alone cannot surface it quickly.

## Who hears what

Every run is assigned an **audience** by the runtime based on where the message arrived from. The model cannot choose or widen its audience.

| Origin | Audience |
| --- | --- |
| Console, TUI, or a direct message from a contact marked as the owner | Owner |
| Direct message from any other contact | That contact |
| Group, channel, or thread | That conversation |
| Heartbeat tasks | Owner (read-only) |
| Cron tasks, `morph run`, subagents | None (no memories and no journal search) |

A group chat is treated as a public square: even when the agent recognizes individual participants, its prompt receives only memories learned in that group plus `public` memories. Anything shared in private direct messages stays excluded from the prompt so it cannot leak into the group.

### Visibility levels

Each memory carries one of three visibility scopes:

- **`private`**: Visible to the owner and to the contact in whose direct message it was learned.
- **`conversation`**: Visible to the owner, the conversation where it was learned, and direct messages with the contact it describes or who stated it.
- **`public`**: Visible to every audience.

Memories saved in a direct message default to `private`; memories saved in a group default to `conversation`. A contact can mark a memory `public` only when the memory is about themselves. Groups cannot mark any memory `public`, whereas the owner can widen any memory's visibility in the Console.

### Rules and attribution

Who may save behavioral rules (memories of type `feedback`):

- **Owner**: May set rules for anything, including global agent behavior.
- **Contact**: May set rules only for interactions with themselves.
- **Group**: Rules are saved only when sent by the owner; requests from other group members are followed within that conversation without being saved as memories.

When one contact states a fact about another person, the memory records `told_by` and the agent treats it as that speaker's claim rather than verified truth.

## Marking the owner

Console and TUI sessions always run as the owner. To be recognized as the owner on external messaging channels, mark each of your channel contacts:

1. Open **Console › Contacts** and select your contact entry.
2. Enable **This is me** (writes `owner: true` into the contact's YAML record, which can also be edited manually).

Only the Console (or direct YAML editing on disk) can set or clear `owner: true`; inbound chat messages can never claim owner status regardless of how a sender identifies themselves. Mark your contact separately for each channel you use.

## Tools

| Tool | Availability | Purpose |
| --- | --- | --- |
| `memory_save` | Always visible | Create or replace a memory (matching subject + name replaces in place). |
| `memory_search` | Discovered via `tool_search` | Search memories accessible to the current audience. |
| `memory_forget` | Discovered via `tool_search` | Delete a memory learned in the current scope (the owner may delete any memory). |
| `journal_search` | Discovered via `tool_search` | Search conversation history accessible to the current audience. |
| `journal_read` | Discovered via `tool_search` | Read a single journal event by ID. |

When `tools.tool_search.enabled: false`, all five tools are exposed directly. Any memory or journal event outside the current audience's scope returns as not found.

### Prompt injection and context budget

- **What gets saved**: System prompt instructions direct the agent to save corrections, confirmed approaches, self-descriptions, and explicit "remember this" requests—and never to save task completion summaries, ephemeral task state, or secrets.
- **Cache-friendly placement**: Accessible memories are injected at the start of each run as a standalone `[[ Saved Memories ]]` message right before the user's message, rather than inside the system prompt. Saving a memory therefore does not invalidate the conversation's system-prompt cache. In **Chat › context meter**, this block appears as its own row under **Current message**.
- **Selection and ranking**: Up to **64 memories** are included per run, ordered by:
  1. Relevant matches against the current message and immediately preceding turn (matched in English, Chinese, or Japanese and tagged `relevant="true"`—cross-language matching is not yet supported).
  2. All `feedback` memories.
  3. Newest remaining memories.
- **Size cap**: Full memory bodies fit within a **6 KiB** total budget (prioritizing relevant entries first); entries beyond that budget include only their short description.

## The reminder

After **8 completed turns** without a `memory_save` in a direct conversation (**20 turns** in a group), the runtime attaches a brief note to the next turn asking the agent whether anything from recent turns is worth saving. This check makes no extra model call and logs `memory_reminder` when triggered (thresholds are initial defaults meant to be tuned from logs).

## Console

**Console › Memories** displays the complete store—including private memories from contacts—organized like Contacts with a secondary navigation column listing **All memories**, **Journal**, and individual **Subjects**:

- **Subjects**: Grouped by *You*, *General*, each contact, and each group. Within a subject, `feedback` rules appear before factual memories. Each entry displays its visibility badge (`Private`, `Conversation`, or `Public`) and formats third-party statements as claims (e.g. `"Alice says: …"`). Open any memory to edit it, change its visibility (switching to `Public` prompts for confirmation), delete it, or jump to its source events in the journal.
- **Journal**: Full-text search across recorded prompts and replies. Events that produced a memory link to that memory, and Console chat events link back to their conversation topic.

Each contact's detail view in **Console › Contacts** also lists memories about that contact. Deleting a contact deletes memories **about** them, while preserving claims they made about others and their historical journal events.

## Storage

| Path | Contents |
| --- | --- |
| `<file_state_dir>/memory.db` | Saved memories and per-conversation reminder counters. |
| `<file_state_dir>/journal/journal.db` | Conversation journal events and projections. |

Both files are owner-only SQLite databases; include them when backing up `file_state_dir`.

On the first run with memories enabled, legacy `persona_brief` and `topic_preferences` fields on contacts are migrated automatically into `private` memories for each contact and removed from the contacts file.

## Turning it off

```yaml
memories:
  enabled: false
```

Disabling memories removes the memory tools (`memory_save`, `memory_search`, `memory_forget`) and the `[[ Saved Memories ]]` prompt injection from runs while leaving existing data in `memory.db` untouched. `journal_search` and `journal_read` stay: the journal is the record of what was said, not a memory, so a setup that keeps its memories elsewhere (for example in a [memory plugin](./plugins.md#a-plugin-that-keeps-the-memories)) can still look history up.

A [memory plugin](./plugins.md#a-plugin-that-keeps-the-memories) that is switched on takes the place of the built-in memories in the runs it serves, whatever `memories.enabled` says: those runs have the plugin's `memory_save`, `memory_search` and `memory_forget`, and `memory.db` is neither read nor written. Nothing in it is deleted, and it is used again when the plugin is switched off.
