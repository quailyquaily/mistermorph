
## factory · review · 2026-12-17 00:05
head: d6b8a5acec75…
verdict: pass
notes:
- [P3] web/console-nsh/components/frame/MobileBottomNav.tsx:258: on Android the More and Agent popup sheets now keep `MENU_POPUP_STYLE.boxShadow` (`inset 0 1px 0 sheen`, `elev3()`) on an `overflow-hidden` box, and their inner options are pressed. The original gate was for the pre-0.8.0 corner-following bug, and the clip-swallows-presses bug is recorded as fixed in nsh 0.6.0 (PORTING.md), so nothing here points at a live Android defect; but no Android device or native build was run, and headless press tests do not exercise Android's touch dispatch. Settle it on a device — sheet options respond, no flicker on the overflow-hidden + active clip switch — and check DialogLayer and the solid buttons in the same pass.
