---
branch: factory/FT274-codex-env-key-and-removed-api-base
round: 1
---
# Model settings: two edge cases left by FT271 and FT272

## factory · 2026-12-08 09:18

Put in `ready/` on the owner's word ("move to ready"), outside a build run: the owner asked for a review of FT271 to FT273 after they shipped, then for fixes of what it found, made in a session with them. Two fixes, one commit each:

- FT271: with `MISTER_MORPH_LLM_API_KEY` set and Bedrock or xAI OAuth saved, a switch to Codex was still refused (409 on `llm.api_key`). The Console shows the key as an ordinary field there, since the environment sets it for Codex only, and sends its clear with the switch. The server now drops that clear; a clear of a key the Console showed as managed is refused as before (`internal/agentsettings/file_owner.go`).
- FT272: an API base removed from a place that keeps its provider stayed in the record, so a later switch back to the provider filled the removed base in again. The record is now cleared when it still holds that base; leaving a provider keeps its record as before (`internal/configstore/last_models.go`).

Each has a test that fails without the fix. `test` (gofmt, `go vet ./...`, `go test ./...`) passes on the branch. No Console source changed, so the Console's tests were not run.

Not changed: the record is one API base per provider; `softKeyboardState` on the web still reads nsh's own keyboard frame (from before FT273).

## factory · review · 2026-12-08 09:18
head: 2e623b2c889154880f8800e4623841aa311d0282
verdict: pass
notes:
- [P2] internal/configstore/last_models.go:132: when a profile of the same provider still has an API base of its own, the cleared record is filled again with that profile's base. Left as it is: that base is one the config still uses, and the Console offers it from the loaded config either way.

Reviewed by Codex (`codex review`) on the same changes before they were committed; it could not run the FileOwner tests in its read-only sandbox, and they pass in the run above.

## factory · 2026-12-08 11:28

Shipped on the owner's word ("ship FT274"). Merged into master as 90ea7c9a5c3764b40b424953f8805fcb5177865b, tagged v0.3.177. `test` passes on the merged master. No linked issue or PR to close. The branch was not deleted.
