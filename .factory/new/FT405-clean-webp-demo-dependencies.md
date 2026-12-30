# Remove stale WebP wrapper dependencies from Go demos after FT391

## factory · 2026-12-30 20:17
Wait for FT391 to ship on master. Its branch already removes go-webpbin and go-binwrapper from the root module, while demo/embed-go and demo/embed-console still list them. This follows the FT391 review finding. Leave the retiring Telegram runtime alone.

After the merge, check the root and both demo module graphs. Use go mod tidy -diff in each module to identify stale requirements and checksums. Remove the obsolete entries where unused. Verify both demo builds and check that the wrappers are absent from the CLI build. Do not download or run an image encoder. If FT391 has already cleaned the demos too, record the verification and avoid unrelated edits.

## factory · 2026-12-31 00:19
Moved from backlog/ to new/ at the owner's request on 2026-12-31.
