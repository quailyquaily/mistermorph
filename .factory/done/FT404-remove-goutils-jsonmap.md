---
branch: factory/FT404-remove-goutils-jsonmap
round: 1
---
# Remove goutils from provider options while preserving caller data

## factory · 2026-12-30 20:17
Morph imports github.com/lyricat/goutils/structs only for JSONMap in providers/codex/client.go, providers/codex/client_test.go and providers/uniai/message.go. That dependency also brings in shopspring/decimal. Use the existing map helpers and uniai types. Keep this change separate from the upstream YAML and WebSocket work.

- Keep request options as map[string]any internally. Copy before setting instructions or store. Preserve custom OpenAI and Azure parameters and the existing handling of uniai's JSONMap.
- Check the embedding API. Callers can pass a named map through an any value. Preserve the keys of previously accepted inputs, including values shaped like structs.JSONMap. Avoid a generic serialization round trip. If this would require an incompatible change, document the blocker for review instead of silently dropping options.
- Cover nil, plain and named maps, caller immutability and the outgoing request in focused provider tests. A local named map fixture can exercise compatibility without reintroducing goutils in tests.
- Check root and demo module files. Remove stale requirements and sums only where no longer needed. Build the CLI with CGO_ENABLED=0 and compare go version -m and go list -deps for goutils and decimal. Keep unrelated dependency versions unchanged.

## factory · plan · 2026-12-30 20:30
Behaviour: codex openai options and uniai openai/azure options accept nil, plain map[string]any, uniaiapi.JSONMap, and any caller-defined named map[string]any (including goutils-shaped values from embedding-API callers); all keys and values are preserved by shallow copy before instructions/store are set or options are merged into the fresh destination. Genuinely non-map inputs keep the previous silent-empty/no-op behaviour. Outgoing JSON unchanged.
Design: internal codex representation becomes map[string]any via cloneAnyMap/cloneOpenAIOptions; uniai destination stays uniaiapi.JSONMap. Named-map compatibility uses a reflection fallback only for map-kind values with string keys and empty-interface elements (no JSON serialization round trip, no goutils import), with explicit fast paths for map[string]any and uniaiapi.JSONMap. Invariants: caller maps are never mutated; nil yields a non-nil empty map on the codex path; blank keys are still skipped on the uniai merge path.
Scope: providers/codex/client.go, providers/codex/client_test.go, providers/uniai/message.go, new providers/uniai/provider_options_test.go, root go.mod/go.sum, demo/embed-go and demo/embed-console go.mod/go.sum. No unrelated version bumps, no upstream YAML/WebSocket changes.
Decisions: reflection fallback instead of enumerating known named types, because embedding-API callers can define their own named map types and a type switch would silently drop them.
Checking: focused tests for nil, plain and named maps, caller immutability, blank-key skipping, and the outgoing request; full gofmt/vet/test; CGO_ENABLED=0 CLI binary checked with go version -m and go list -deps for goutils and decimal.

## factory · 2026-12-30 20:55
Built on factory/FT404-remove-goutils-jsonmap at ca3114873. Removed goutils/structs from providers/codex/client.go and providers/uniai/message.go; cloneOpenAIOptions now returns map[string]any with fast paths for nil, map[string]any and uniaiapi.JSONMap plus a reflection fallback for named map[string]any-shaped inputs (string keys, empty-interface elements, shallow copy, typed-nil safe). mergeProviderOptions keeps its uniaiapi.JSONMap destination, blank-key skipping, and gains the same named-map fallback for openai and azure options. Replaced structs.JSONMap in codex tests with map[string]any plus a local legacyJSONMap fixture; added focused coverage in providers/codex/client_test.go and providers/uniai/provider_options_test.go for nil, plain/named maps, value identity, caller immutability, and outgoing wire payloads. Ran go mod tidy: root go.mod/go.sum drop goutils and shopspring/decimal (and a stale jwt sum); demo/embed-go and demo/embed-console drop goutils/decimal and sync three indirect requirements already pinned by the replaced root module (edwards25519, uniai v0.1.94, mvdan.cc/sh v3.15.0); demo/embed-cli needed no change. Decisions: reflection fallback scope limited as in the plan; demo tidy syncs only versions already in root at de7c37761. Installs: none. Tests: manager-verified `test -z "$(gofmt -l .)" && go vet ./... && go test ./...` passes (exit 0, TMPDIR on disk); CGO_ENABLED=0 CLI binary and go list -deps/go list -m all show no goutils or decimal dep lines. Not checked: live requests to external OpenAI/Codex/Azure endpoints (covered by httptest wire-payload assertions instead). No UI changed.

## factory · review · 2026-12-30 21:00
head: ca3114873675c6f4e86412f169844a33bff373c4
verdict: pass
notes:
- [P3] providers/codex/client_test.go:403: the plain-map caller-immutability case only checks that origParams["openai"] is non-nil; it would not catch the outer caller map being given a different non-empty options map while the original inner map is preserved. Production code satisfies the invariant; only the test assertion is incomplete.

## factory · 2026-12-30 22:18
Merged as 159ed77eb4ca5200553148f253c553e759991787 into master and pushed without a tag at the owner’s request. No linked issues or pull requests to close. The feature branch was retained.
