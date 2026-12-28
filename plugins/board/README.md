# Board

A four-column Kanban board — **To do → Doing → Review → Done** — whose cards are worked on by conversations of their own. Moving a card to Doing starts a Console topic for it (optionally in a fresh Git worktree); when that topic's work settles, the card moves to Review by itself. The board runs outside the agent's turns and spends no model tokens of its own: only the cards' conversations do.

```bash
morph plugins install https://github.com/quailyquaily/mistermorph/tree/master/plugins/board
# or, from a checkout:
morph plugins install ./plugins/board
```

It needs the Console (`morph console`, or the desktop app): the board creates and watches Console topics, so under `morph run` or a channel-only runtime the page shows that it cannot reach its conversations.

## What is in it

| Part | File | What it does |
| --- | --- | --- |
| Model | `lib/board.js` | Every rule of the board. The three modules below import it; none keeps a copy of the boards. |
| Background service | `service.js` | Once a second: asks the runtime about the conversations of the cards in Doing, settles them, starts what is to be started, sends follow-ups. |
| Tools | `tools.js` | `plugin_board__board_list`, `board_show`, `board_add_card`, `board_move_card`, `board_send_followup`, offered on demand (`$plugin_board`, or through `tool_search`). |
| Console page | `canvas/index.html`, `canvas/actions.js` | The board itself, in the Console's navigation and as a tab beside a conversation. |
| Script | `scripts/board.sh` | What JavaScript in the plugin runtime cannot do: write `.mistermorph/boards.json`, run `gh`, `tea` and `git worktree`. |

## How a card moves

- **To do.** Where cards wait, in order. With **Auto-run** on, the board starts the top card whenever fewer cards are in Doing than the board's number (default 3, at most 12), outside its **pause hours** (`09:00-18:00`, local time; several ranges are separated by commas, and one may run past midnight). Hours that do not read are ignored, and the board says so. With Auto-run off, nothing starts until you move a card.
- **Doing.** A card that arrives here without a conversation gets one: a topic in the board's workspace, in a new Git worktree when the board says so, with the board's (or the card's) coding CLI or model profile. The task is the card's title and text, followed by a `[Board context]` footer that names the board, the card, the other cards at work and the board's tools. If the topic cannot be made, the card goes back to To do with the reason, and is not started again until you edit or move it.
  - A conversation that waits for you (an approval, a question) keeps its card in Doing, marked **Needs you**, with what it asks.
  - A conversation that has finished, and has stayed finished for four seconds, moves its card to **Review** with its last reply. Only what finished after the card entered Doing counts.
  - A run that failed or was stopped keeps the card in Doing, marked Needs you.
- **Review.** Read the reply, open the conversation, or type a follow-up: sending one moves the card back to Doing.
- **Done.** Only you, or a tool call, put a card here (or back in To do). A Done card whose conversation had a worktree offers **Remove worktree**; a card that came from an issue closes that issue.

## The page

Open **Board** in the Console's navigation, or as a tab beside a conversation (there it opens on the board of that conversation's workspace). A wide page shows the four columns side by side; a narrow one shows one column at a time under four tabs. Cards move with their arrow buttons or by dragging; **Open** jumps into the card's conversation.

## Sharing a board through Git

Switch on **Share in project** in a board's settings and the board's cards are written to `<workspace>/.mistermorph/boards.json`: the board's `id` and `name`, and of each card `id`, `title`, `body`, `column`, `order`, `coder`, `model_profile`, `created_at`, `updated_at` — nothing else. Keys are sorted, boards and cards are in id order, so the same boards give the same bytes and Git merges them line by line. Commit the file like any other.

Everything about *this machine* — the workspace folder, the number of slots, pause hours, which conversation and worktree a card has, its last reply, errors, history — stays in the plugin's data folder.

When the file changed under the board (a `git pull`), it is read in before it is written: of two versions of a card the one changed last wins, cards the file adds are added, and a card that was shared and is gone from the file is removed. A card that is in Doing in the file but has no conversation here is shown as **Doing elsewhere** and starts nothing on this machine; a board that arrives through the file starts with Auto-run off.

A file that is not valid JSON, such as one with merge conflict markers, or that is JSON but not a boards file through and through (no `boards` list, a board without a `cards` list, a card without an `id`, a field of the wrong kind, another `version`) is **left untouched** and nothing is read from it: no card is added, changed or removed here because of it. The board shows the problem, and reads and writes again after you fixed the file and pressed **Write project file now**.

The same goes for a file that cannot be taken in whole. An id names one thing: a card id is in the file once, not once per board, and is not also a board's id; and a board or card of the file must not be something else on this machine already (a card of another board, a board of another workspace or one that is not shared). A file with more new cards or boards than there is room for (400 cards a board, 24 boards) is refused in the same way. So a file is read in with every board and card it has, or not at all.

The file is written while the board's page is open, and a few seconds after any conversation's turn ends (a `TurnEnd` hook), whichever comes first.

## Issues from GitHub or Gitea

In a board's settings choose **GitHub (gh)** or **Gitea (tea)**, optionally a label and a repository (else the workspace's own). **Import open issues** then runs, on the agent's machine and with your own sign-in:

```bash
gh issue list --state open --limit 50 --json number,title,body,url [--label L] --repo R
tea issues list --state open --limit 50 --output json --fields index,title,body,url [--labels L] --repo R
```

and adds a To do card for each issue that has none yet. When such a card reaches Done, `gh issue close <n> --repo R` or `tea issues close <n> --repo R` closes its issue. No model is involved in either. An issue whose card you deleted is not imported again.

`R` is always a repository by name. When the board names none, the script first asks which repository the workspace folder is of, and lists that one: `gh repo view --json url` for GitHub (`owner/name`, or `host/owner/name` away from github.com), and for Gitea the `owner/name` of the folder's git remote (`origin`, or the only remote there is). If that gives no repository, nothing is imported and the board says so; name the repository in the board's settings then.

A card remembers the provider and repository its issue was imported from, and closes it there: changing the board's workspace folder, repository or provider later does not move the cards you already have, and the same number in another repository is another issue with a card of its own. A card from an earlier version of the plugin that does not say which repository its issue is in takes the one its issue link names; without a link its issue is not closed for you (the card's issue chip says so), and may be imported once more as a new card.

## Tools

| Tool | Arguments |
| --- | --- |
| `board_list` | — |
| `board_show` | `board_id?`, or `card_id` for one card in full |
| `board_add_card` | `title`, `body?`, `column?` (`todo` or `doing`), `coder?`, `model_profile?`, `board_id?` |
| `board_move_card` | `card_id`, `column` |
| `board_send_followup` | `card_id`, `text` |

Without `board_id` a call means the board of the workspace (or card worktree) it runs in, else the only board. `board_add_card` makes a board for the current workspace when there is none.

## Limits

- All boards live in one state file of at most 1 MB. Before it would overflow, card histories are dropped; then a change is refused with a message that says to delete finished cards. A board holds at most 400 cards, a card's text 8,000 characters.
- The service, the tools and the page each read the state, change it and write it whole; the last write wins. Two changes within the same few milliseconds can lose one of them. What the script was asked to do stays asked until it is answered, so a lost answer is done again.
- A card that arrives through the shared file is started like one of your own when Auto-run is on, and its text is the task an agent then works on: share a board only with people whose tasks you would run.
- Sharing has no locking: two people who both run Auto-run on a shared board may both start the same To do card.
- `Remove worktree` only removes a folder that `git worktree list` of the board's workspace names, and never the repository itself. A worktree with uncommitted changes is kept; the card then offers **Force remove worktree**.
- The `tea` commands follow tea's documented flags and were tested against a stand-in, not a Gitea server.
