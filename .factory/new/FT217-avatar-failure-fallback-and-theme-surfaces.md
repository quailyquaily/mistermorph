# Avatar failures: reuse existing defaults and theme-aware surfaces

## factory · 2026-11-30 16:59
Recorded by the manager from the owner’s request. This is requirements intake only: add to new/; do not implement, build, review, ship or deploy in this intake. Owner wording and manager-derived acceptance are separated below; no owner signature is impersonated.

### Owner request (translated)
In dark appearance, a Telegram avatar that cannot be fetched looks white. Make every unavailable-avatar case use its existing default-avatar behavior consistently. This includes the previously investigated avatar issue, not only the three subsequent Solo UI requests.

### Verified current scope
- Follow up on completed FT201; do not repeat its delivered placeholder-theme change. Current ContactAvatar.tsx already uses theme avatar/avatar-foreground tokens, keeps initials (or ?) until its loaded URL matches, and evicts the cached download on image error. The earlier claim that it always has bg-white or hides initials as soon as a URL exists is outdated on this base.
- ContactAvatar still intentionally uses white backing for a loaded photo. Trace the reported Telegram case through download, cache, image decoding and actual drawing before choosing a fix. A blank/invalid/zero-dimension image that does not raise onError is an investigation case, not a confirmed root cause. Do not classify a URL or successful HTTP response alone as a usable photo.
- ContactCard.tsx KindAvatar still draws its kind badge with bg-white; adapt the decorative badge surface and icon contrast to the theme while preserving geometry and identity marks. Do not indiscriminately recolor legitimate photo pixels or transparency backing.
- AgentSwitcher.tsx AgentAvatar has an existing empty-disc default and no image failure handler. ImageUploadField.tsx ImageFace has existing defaultImage/defaultMarkup/cube choices but no preview failure handler. Reuse each context's own defaults on failure, including inline and dialog previews. Do not replace all missing avatars with the app logo. Inventory other avatar call sites for the same failure pattern; exclude unrelated content images/provider logos.

### Derived acceptance / implementation guidance
- Absent URL, download failure, unusable cached bytes, decode error and unusable/zero-size image results leave a visible context-appropriate default, not a white or empty image covering it. Keep defaults during loading until usable image evidence exists, without adding arbitrary per-avatar pollers or speculative networking changes.
- Preserve valid cached images, cache reuse and endpoint isolation. Broken cache entries may be invalidated; do not clear all successful caches on every refresh. A source/identity/endpoint change resets failure/loading state correctly; late events from a previous source cannot hide the current default or overwrite a newer image. A valid new source can recover after failure.
- Contacts preserve initials and ? for blank names; agent/upload defaults retain their existing meaning. Ordinary and notched avatars, badges and representative sizes remain legible in light and dark themes and on live theme switch. Preserve click targets, clipping and loaded photos.
- Add focused lifecycle/regression coverage including recycled rows, direct URL vs downloaded image, valid vs corrupt cache, failed preview then replacement, late events and no-error unusable image evidence supported by the runtime. Inspect the Telegram path with available fixtures; report any real Telegram/native reproduction not possible.
- When implemented, run configured Go gates, Console nsh check and scripts/test.sh; visually inspect representative contact/agent/upload cases on desktop and phone-sized layouts in both themes. Record actual native/browser checks separately.

### Intake evidence and verification limits
Read current remote factory_board `93d01242d4087e60d0d6a8796b6d379ef7c70432`, configuration and all numbered-item filenames across board states; checked related FT201/FT215/FT165 and current master `f170616ebf73c0766a1fd04d0a515dc3d273c700` source entry points above. No equivalent new/review/ready item exists at intake. Recheck the base and related shared components before implementation. Source inspection only: no product code changed, no builds/tests or browser/native checks performed in this intake.
