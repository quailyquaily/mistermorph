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
