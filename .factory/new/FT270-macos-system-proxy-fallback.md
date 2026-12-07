---
source: pr #95
---
# macOS: use the system proxy as a fallback for Morph runtimes

## lyric · 2026-12-07 22:02
Copied from GitHub PR #95 (`Use the macOS system proxy as a fallback for Morph runtimes`, by
linhui0813-byte). Take the PR in: build from its head, keep what it does, and fix only what stops
it from passing here.

What the PR says it does: on macOS, when none of `HTTP_PROXY`, `HTTPS_PROXY` and `ALL_PROXY` is set
(either case), the `morph` binary asks CFNetwork for the machine's static HTTP/HTTPS or SOCKS proxy
and uses it for Go's default HTTP transport. An explicit launch environment still wins, and
loopback, `NO_PROXY` and the OS bypass rules are respected. It adds no config keys or flags, does
not evaluate PAC/WPAD or read proxy credentials, and changes nothing on other platforms. The new
code is `internal/systemproxy`, called from `cmd/mistermorph/main.go`.

Check in particular:

- The PR had no CI run. Its author reports two failing tests on their Mac (the install
  secret-store warning test and the image-reference path test) and says both also fail on the
  unmodified base; confirm that or name what this branch causes.
- That the Linux and Windows builds are unaffected, and that the macOS code builds with
  `CGO_ENABLED=0` as the PR says.
