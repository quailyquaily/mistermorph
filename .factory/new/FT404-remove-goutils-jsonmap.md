# Remove goutils from provider options while preserving caller data

## factory · 2026-12-30 20:17
Morph imports github.com/lyricat/goutils/structs only for JSONMap in providers/codex/client.go, providers/codex/client_test.go and providers/uniai/message.go. That dependency also brings in shopspring/decimal. Use the existing map helpers and uniai types. Keep this change separate from the upstream YAML and WebSocket work.

- Keep request options as map[string]any internally. Copy before setting instructions or store. Preserve custom OpenAI and Azure parameters and the existing handling of uniai's JSONMap.
- Check the embedding API. Callers can pass a named map through an any value. Preserve the keys of previously accepted inputs, including values shaped like structs.JSONMap. Avoid a generic serialization round trip. If this would require an incompatible change, document the blocker for review instead of silently dropping options.
- Cover nil, plain and named maps, caller immutability and the outgoing request in focused provider tests. A local named map fixture can exercise compatibility without reintroducing goutils in tests.
- Check root and demo module files. Remove stale requirements and sums only where no longer needed. Build the CLI with CGO_ENABLED=0 and compare go version -m and go list -deps for goutils and decimal. Keep unrelated dependency versions unchanged.
