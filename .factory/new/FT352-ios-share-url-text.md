# iOS share extension: receive URLs and text into a new topic or Solo

## lyric · 2026-12-25 23:18

Align iOS with Android sharing: Morph appears in the iOS share sheet, and shared URLs/text land in the composer the same way as FT350 — new-topic draft in Topics mode, `_solo` draft in Solo mode, nothing auto-sent.

**Gate: do not build before FT351 answers yes (with evidence) on appex embedding and App Group handoff.** If FT351 ends blocked, this item goes back to backlog with that section quoted; do not implement on a workaround (no URL-scheme forced launch) without the owner's explicit say-so.

### Required behaviour (mirror FT350 semantics)

1. A native Share Extension with `NSExtensionActivationRule` covering WebURL and Text (files only if FT351 evidence supports including them within extension memory limits; otherwise URL+text for this item).
2. The extension extracts items via `NSExtensionItem` / `NSItemProvider` (URL, title when provided, plain text), copies/stages them into the App Group container, and completes. It must clearly distinguish "staged in Morph" from "sent".
3. The main app, on next activation, consumes the pending share exactly once through the same host contract as Android (`morph.share.pending` shape: items with text/subject and any file references), then routes it: Topics -> new-topic draft, Solo -> `_solo` draft.
4. Composer insertion identical to FT350: empty draft filled, non-empty draft appended to (never overwritten), `subject\ntext` composition, existing default body only when there are files and no text.
5. Limits/safety identical to FT350: 64 KiB text cap with safe truncation; URLs are plain text — no fetching, preview expansion, or scheme filtering by the app; nothing auto-sent (this is also the anti-phishing property).
6. Duplicate consumption guard: consume-once semantics across activation, extension completion, and relaunch; staged content removed after consumption or expiry.
7. UX copy sets the iOS expectation: after sharing, the user switches back to Morph manually (system limitation, confirmed in FT351). The share extension's completion state must not claim the message was sent.

### Out of scope

- Android changes (FT350).
- Opening Morph automatically from the extension.
- Background upload scheduling; upload happens through the existing composer/send flow.
- Rich/HTML text.

### Acceptance

- On a real iOS device: sharing a web page from Safari/Chrome to Morph stages `title + URL`; switching back to Morph shows it in the composer (new topic or Solo per active mode), unsent, draft-safe.
- Pure text share works; repeated app activations do not duplicate the insertion.
- No network request to the shared URL between share and send.
- Signed extension + main app ship together (both bundle IDs, App Group entitlement, provisioning) and pass the repo's iOS packaging checks; App Review guideline 4.4 considerations noted in the build report.
- Console tests for the shared pending-share contract pass (`nsh check`, `web/console-nsh/scripts/test.sh` per factory rules), plus any native-side tests the toolchain supports.

### References

- FT351 spike findings (gate — read its report section before planning).
- FT350 for the Android semantics this item mirrors.
- CC investigation 2026-12-25 on `origin/master@0b8f8dd86`: nsh 0.10.1 `ios.extensions` support exists (prebuilt appex embed/sign), repo currently has no iOS extension/App Group setup.
