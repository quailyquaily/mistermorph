---
branch: factory/FT241-contacts-send-dialog-text-button-and-hint-removal
round: 1
---
# Contacts send dialog: a text "Send" button, and no hint under the textarea

## lyric · 2026-12-02 00:35
New UI fix for morph:
1. Send message dialog, replace the icon send button to a text button, label "Send".
2. And remove the description under the textarea.
Add to new/

## Where

`web/console-nsh/pages/contacts/ContactsPage.tsx`, the send `Modal` (`testID="contact-send-dialog"`).

## 1. Text "Send" button

The submit button (`testID="contact-send-submit"`) currently passes `icon="PhPaperPlaneTilt"` together with `label={t("contacts_send_submit")}`. In `Button` (`components/ui.tsx`), when an icon is present the glyph is the whole face and the label is not drawn — so the button reads as a plane icon only. Drop the `icon` prop so the label renders as a plain text button reading **Send**.

- Keep `variant="primary"`, `size="md"`, `loading={sendBusy()}`, `disabled={!sendText().trim() || sendBusy()}`, `onPress`, and `testID="contact-send-submit"`.
- The label is already the localized `contacts_send_submit` ("Send" / "发送" / "送信"); no new key needed.
- Cancel stays as is.

## 2. Remove the hint under the textarea

Remove the `Note text={t("contacts_send_hint")}` line directly under the send `TextField`. The textarea, its placeholder, the error `InlineNotice`, and the footer buttons stay.

- `contacts_send_hint` can stay in the i18n tables (harmless) or be dropped; either is fine, but do not remove it if it leaves a dangling call site.

## Scope

Contacts → send-message dialog only. No change to `sendMessage()` behavior, the task text, the contact card, or other dialogs. Nothing about how the message is sent changes.

## Checks

- The submit button shows a text label "Send" (no plane glyph), in every locale.
- The hint text is gone; placeholder, error notice and both footer buttons still render.
- `contact-send-submit` disabled/enabled states and the send flow still pass (`web/console-nsh/tests/contacts.test.tsx`, ~L302–313 use the testID).
- `nsh check` and `scripts/test.sh` pass.


## factory · plan · 2026-12-02 06:25
Behaviour:
- The send-message dialog (`testID="contact-send-dialog"`) footer submit button shows the text label "Send" (localized via `contacts_send_submit`) instead of the plane glyph face.
- It keeps `variant="primary"`, `size="md"`, `loading={sendBusy()}`, `disabled={!sendText().trim() || sendBusy()}`, `onPress` and `testID="contact-send-submit"`: disabled when the textarea is empty or a send is in flight, enabled otherwise; pressing it sends as before.
- No hint line under the textarea; the textarea, its placeholder, the error `InlineNotice` and both footer buttons still render.

Scope: `web/console-nsh/pages/contacts/ContactsPage.tsx`, the send `Modal` only. Left out: `sendMessage()` behavior, the task text, the contact card, other dialogs and pages.

Decisions:
- Drop the `icon="PhPaperPlaneTilt"` prop from the submit button and keep `label`. In `Button` (`components/ui.tsx`) an icon makes the glyph the whole face, so without it the localized label is drawn. No new i18n key.
- Remove the `<Note text={t("contacts_send_hint")} class="leading-normal" />` line; keep the `contacts_send_hint` entries in the i18n tables (harmless, and removing them would touch all three locale tables).

Checking: `nsh check` in `web/console-nsh`; `web/console-nsh/scripts/test.sh` (the Console's required test run); and the repository `test` command.

## factory · 2026-12-02 06:35
Built on `factory/FT241-contacts-send-dialog-text-button-and-hint-removal` (start point `origin/master` at `17aa643b`).

What changed (commit `4c8c19a4`):
- `web/console-nsh/pages/contacts/ContactsPage.tsx`: dropped `icon="PhPaperPlaneTilt"` from `contact-send-submit` so its localized label renders, and removed the `contacts_send_hint` `Note` under the send `TextField`. Nothing else in the dialog changed.
- `web/console-nsh/tests/contacts.test.tsx`: the existing send test now also asserts the button shows "Send", Cancel is present, and the hint is gone.

Decisions: `contacts_send_hint` stays in the language tables, now unused. The existing test was extended rather than a new one added.

Installs: none.

Test result:
- Repository `test` (`gofmt`, `go vet ./...`, `go test ./...`): passes.
- `nsh check`: passes. `web/console-nsh/tests/contacts.test.tsx`: 12/12 pass.
- `web/console-nsh/scripts/test.sh`: 220 files, 2 fail — `tests/todo-calendar.test.tsx` (6/10; run times shifted by 9 hours on this JST machine) and `tests/web/chat-composer-rows.test.tsx` in Chrome (1/2). Both fail the same way on a clean copy of the base commit, so they are not from this item. `tests/chat-attachments.test.tsx` failed once in the parallel run and passed when re-run alone.

Not checked: the dialog was not looked at on screen in a browser, on desktop or on Android; the checks are headless. The Chinese and Japanese labels were not rendered (their strings are unchanged).

## factory · review · 2026-12-02 06:56
head: 4c8c19a4107d80d94e751f24390d4ef81160392d
verdict: pass
notes:
- [P3] web/console-nsh/tests/contacts.test.tsx:302: the new assertions are English ("Send", "Cancel") only; the zh/ja labels are unchanged and untested.
- The dialog was not looked at on screen (phone or desktop); the checks are headless, as in the build.

## factory · 2026-12-02 07:05
merged into `master` at `02780e44` (tag `v0.3.161`). No linked issue or PR. Branch kept (ship actions are merge, tag, push).
