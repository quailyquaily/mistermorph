---
branch: factory/FT405-clean-webp-demo-dependencies
round: 1
---
# Remove stale WebP wrapper dependencies from Go demos after FT391

## factory · 2026-12-30 20:17
Wait for FT391 to ship on master. Its branch already removes go-webpbin and go-binwrapper from the root module, while demo/embed-go and demo/embed-console still list them. This follows the FT391 review finding. Leave the retiring Telegram runtime alone.

After the merge, check the root and both demo module graphs. Use go mod tidy -diff in each module to identify stale requirements and checksums. Remove the obsolete entries where unused. Verify both demo builds and check that the wrappers are absent from the CLI build. Do not download or run an image encoder. If FT391 has already cleaned the demos too, record the verification and avoid unrelated edits.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.

## factory · plan · 2026-12-31 04:10
Behaviour: FT391 is merged on master (96165a254) and the root module no longer requires go-webpbin/go-binwrapper, but demo/embed-go and demo/embed-console still list both as indirect in go.mod/go.sum. After this build, `go mod tidy -diff` is clean in root and all three demos, the nickalie wrappers appear in none of those go.mod/go.sum files (and not in the CLI dependency list), and both affected demos still build. No image encoder is downloaded or run, and the retiring Telegram runtime (internal/telegramlegacy) is left alone.
Design: The module graphs are the source of truth. The demos require mistermorph via replace to the root; since the root no longer requires the wrappers, `go mod tidy` in each demo drops them if unused. No code changes; only demo go.mod/go.sum change, and only by tidy.
Scope: In — demo/embed-go/go.mod, demo/embed-go/go.sum, demo/embed-console/go.mod, demo/embed-console/go.sum. Out — root and demo/embed-cli module files (verify only), any source or docs changes, Telegram legacy code.
Decisions: Use `go mod tidy` rather than manual line edits so checksums stay consistent. If a wrapper remained after tidy because something still imports it, report the referencing file instead of inventing a code change.
Checking: `go mod tidy -diff` in root, demo/embed-go, demo/embed-console and demo/embed-cli before and after; `go build ./...` in both affected demos; `go list -deps ./cmd/mistermorph` shows no nickalie/go-webpbin/go-binwrapper (golang.org/x/image/webp is a different, pre-existing pure-Go decoder and is out of scope); full test command below.

## factory · 2026-12-31 04:10
Built on `factory/FT405-clean-webp-demo-dependencies` (a4a3b7265): `go mod tidy` in demo/embed-go and demo/embed-console dropped github.com/nickalie/go-webpbin and github.com/nickalie/go-binwrapper from both go.mod files and their go.sum checksums (4 files, 12 deletions, no code changes). Root and demo/embed-cli needed no changes.
Decisions: tidy only, no manual edits; wrappers were unused after FT391, so no referencing code remained.
Installs: none beyond restoring pinned modules / the go1.27.5 toolchain already used by the repository (not listed per factory rules).
Tests: `go mod tidy -diff` clean in root, demo/embed-go, demo/embed-console and demo/embed-cli; `go build ./...` passes in demo/embed-go and demo/embed-console; `go list -deps ./cmd/mistermorph` contains no nickalie wrapper. Full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (gofmt clean, vet ok, go test ./... exit 0).
Not checked: running the demos (they need a provider/network and were not run); no encoder was downloaded or run, per the item.
Outside dir: none recorded for this item.

## factory · review · 2026-12-31 04:15
head: a4a3b7265651e4a210ed79fa54d6ff342c2d7acb
verdict: pass
notes:
- Independent review (Codex) reran the full gate `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` (exit 0), `go mod tidy -diff` clean in root, demo/embed-go, demo/embed-console and demo/embed-cli, `go mod graph` / `go list -deps ./cmd/mistermorph` / grep over go.mod/go.sum show no nickalie/go-webpbin/go-binwrapper anywhere, and both affected demos build. Diff is exactly the 4 in-scope files (12 deletions, tidy-only); root, demo/embed-cli, internal/telegramlegacy and all `never` paths untouched; no encoder downloaded or run. No P0/P1/P2/P3 findings; installs: none; outside dir: none.

## factory · 2026-12-31 09:14
Shipped to master in merge 9543ba0ab46c30528330acc3eea297018079a7d5, tagged v0.3.227 and pushed. No linked issue or PR to close. Branch left in place (ship has no clean step).
