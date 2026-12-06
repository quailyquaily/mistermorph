---
branch: factory/FT266-login-desc-and-reaction-emoji
round: 1
---
# Login description removal, and reaction emoji at the bubble's left bottom

## lyric · 2026-12-06 15:00

UI fix of morph:

on login view, below the server row, there is a description, remove it.

When the agent responds with the emoji to the user's input in the console, let the emoji attach to the left bottom of the bubble.

## factory · plan · 2026-12-06 16:27

Behaviour
- Login view (web/console-nsh/pages/login/LoginPage.tsx): remove the description under the server row (the login_server_note line, phone app only), so nothing sits under the server row on any platform; the label, address and Set/Change button stay, no gap left behind.
- Reaction emoji (web/console-nsh/components/chat/ChatHistoryItem.tsx): a user message's reaction emoji attaches to the bubble's bottom-left corner as a small badge overlapping the corner (absolute on the bubble's box), where it was a whole line centred below the bubble. It must not move the bubble or the time/Edit/Copy row; keep the emoji, its text size and accessibilityLabel "Agent reaction", user messages only.

Scope
- Change: pages/login/LoginPage.tsx, components/chat/ChatHistoryItem.tsx, components/chat/userBubble.ts, lib/i18n/index.js, and the Console tests.
- Left out on purpose: no backend, runtime API or docs change (the reaction data path is unchanged); no config key changes, so the example and local config files stay; nothing under the workflows, the factory settings or secrets.

Decisions
- Remove login_server_note from every language table (the i18n-languages test requires each language to hold exactly the English key set).
- Read "attach to the left bottom of the bubble" as a small badge overlapping the bottom-left corner (the common chat idiom), not a centred line below it; offset chosen so it overlaps the corner and clears the actions row.
- Keep the reaction data path (item.reaction from user_reaction); only its position changes.

Checking
- New tests/chat-reaction.test.tsx with a fixture: the badge sits on the bubble's bottom-left corner and overlaps it; a message without a reaction shows none; a reaction arriving late moves neither the bubble nor the row under it.
- tests/login-server.test.tsx updated: the note assertion goes, the server row still shows its label, address and Change button.
- nsh check in the Console, the Console's scripts/test.sh, and the repository test gate; the login page and badge were not looked at in a running app.

## factory · 2026-12-06 16:27

Built on branch factory/FT266-login-desc-and-reaction-emoji (head 66a331ad).

What changed
- LoginPage.tsx: the login_server_note line under the server row is gone (it was phone-only); login_server_note removed from all seven language tables in lib/i18n/index.js.
- ChatHistoryItem.tsx and userBubble.ts: a new REACTION_CLASS badge, absolute on the bubble's box, 8pt left and 6pt below the bubble's bottom-left corner, a fixed 20pt box so the overlap does not depend on glyph width; pointerEvents none so text under it stays selectable. The old whole line below the bubble is removed.
- Tests: new tests/chat-reaction.test.tsx with tests/fixtures/chat-reaction-app.tsx; tests/login-server.test.tsx updated.
- web/console-nsh/.gitignore: /target/ (the nsh-extra build output) ignored, in a second commit.

Decisions
- Badge offset 8pt out, 6pt below, the rest over the corner; 6pt clears the actions row 7pt under the bubble.
- Fixed 20pt box so overlap is independent of the emoji's drawn width.
- Build output ignored in the Console's own .gitignore (it is the Console's build output).

Test result
- Go gate (gofmt, go vet ./..., go test ./...): pass, 175 packages ok.
- nsh check: pass, no errors.
- Console scripts/test.sh: 229 of 230 files ok; scripts/color-steps.test.mjs failed on components/chat/ChatModeMenu.tsx:124 bg-background, a file this item does not touch, and the same failure is recorded on the base (FT264). tests/chat-jump-latest.test.tsx failed beside the others and passed on its own re-run.
- Not checked: the login page and the bubble badge were not looked at in a running app (web, desktop or Android); whether Android draws the part of the badge hanging outside the bubble's box is unconfirmed.

## factory · review · 2026-12-06 16:42
head: 66a331ad65dbf994b0770fcc286f9c6ad16d57af
verdict: pass
notes:
- The badge is a 20pt box 8pt left of the bubble and 6pt below its bottom edge, 12x14pt of it over the corner; measured 1280 and 390 wide: it overlaps the corner, clears the actions row by 1pt and the text (15pt in) and file pill content.
- Nothing regresses: the bubble, the 7pt gap and the actions row are identical with and without a reaction, arrival and removal included (the new test and Chrome agree); a sent row keeps at least 48pt of left room, and nsh Android's Box sets setClipChildren(false), so the overhang is not clipped.
- Only non-defect residual: at the largest font setting the fixed 20pt box reaches ~4pt into the actions row without ink overlap; the new test covers default size only.

## factory · 2026-12-06 17:22
Shipped in v0.3.173. Merged into master as 881f1407 (merge commit), from factory/FT266-login-desc-and-reaction-emoji (head 66a331ad). Tests on merged base: gofmt clean, go vet clean, go test ./... all 176 packages pass; nsh check passes; the Console's scripts/test.sh: 232 files, 1 failed — scripts/color-steps.test.mjs on components/chat/ChatModeMenu.tsx:124 bg-background, a pre-existing base failure on origin/master, in a file this item does not touch. No linked issue or PR (source: none). Branch not deleted (clean is off).
