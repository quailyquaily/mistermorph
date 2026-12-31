# Recheck YAML and WebSocket dependencies after upstream uniai changes

## factory · 2026-12-30 20:17
Track https://github.com/quailyquaily/uniai/issues/27. Revisit when the upstream maintainers respond or publish a relevant release. The downstream CLI currently links both YAML module paths and both WebSocket modules.

- Check whether uniai pricing and CLI readers have moved off gopkg.in/yaml.v3. Viper already uses go.yaml.in/yaml/v3. Changing only Morph's imports left both modules in a trial build.
- When the upstream path permits consolidation, verify YAML nodes, aliases, comments, config round trips and pricing results. Check exported types for embedding compatibility. Follow the repository's model catalog rules for any uniai upgrade.
- Compare a minimal chat client with Realtime speech and the actual Morph CLI. Keep the existing transport if splitting it would break speech or require rewriting the Console and Relay clients.
- Report the module differences with go list -deps and go version -m. Avoid unrelated SDK upgrades or a forced transport swap.

## factory · 2026-12-31 21:53
Closed at the owner’s request. Local master commit 17f0eec39 upgraded uniai to v0.2.0. The CLI now uses go.yaml.in/yaml/v3 and github.com/coder/websocket. No separate dependency follow-up is needed.
