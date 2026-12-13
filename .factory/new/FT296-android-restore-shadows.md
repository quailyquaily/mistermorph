# Android: restore box shadows on bottom nav, capsule and toolbar

## lyric · 2026-12-13 08:06
移动端（Android）的底部导航、capsule、toolbar 都没有投影，而 iOS / web / 手机浏览器有。这是 Android 分支上刻意关掉的，理由已经过时，现在要放开。

## Scope
- capsule: `web/console-nsh/components/frame/mobileBar.tsx:247`（Android 分支 `boxShadow: undefined`）
- toolbar: `phoneBar.tsx:86`（`platform.os === "android" ? undefined : barShadow()`）
- 底部导航：同文件内的 bottom nav 投影处，同样放开
- 放开后三处与 iOS/web 使用同一个投影值（`barShadow()`），不做第二套样式

## Background / evidence
- 当初关掉的理由（注释）：Android 投影"不跟随圆角"。2026-11 最早实现时可能成立，但现在 nsh 0.8.0 Android 源码 `Decor.java` 已按视图圆角生成投影形状，理由不成立。
- 设计稿 `design/floating-page-bar.md` 要求 Android 也有 shadow；设置页 SaveBar 并没有排除 Android，现状自相矛盾。

## Acceptance criteria
- Android 真机：底部导航、capsule、toolbar 均显示投影，投影形状跟随圆角。
- 点击回归：带 `overflow-hidden` 的可点击容器在 Android 上加外投影会收不到点击（见 `PORTING.md`）。capsule/toolbar 容器已验证无此问题；底部导航放开后必须在 Android 真机验证所有按钮可点击。
- iOS 与 web 行为不变。
