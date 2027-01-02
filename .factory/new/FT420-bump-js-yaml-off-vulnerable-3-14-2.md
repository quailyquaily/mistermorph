# Bump js-yaml off vulnerable 3.14.2 (direct + gray-matter transitive)

## lyric · 2027-01-02 11:50

From pwn.watch daily scan 2027-01-02 (mistermorph f488a8489): `npm:js-yaml@3.14.2` is in the affected range for CVE-2026-162278 / GHSA-2xrw-5p2q-h55j (live/high). https://pwn.watch/i/js-yaml-cve-2026-162278

Current state on master:
- `web/vitepress/package.json` devDependencies: `"js-yaml": "3.14.2"` (direct).
- `web/vitepress/pnpm-lock.yaml`: `js-yaml@3.14.2` as both the direct dependency and the transitive dependency of `gray-matter@4.0.3` (gray-matter pins `js-yaml: 3.14.2`).
- Only in-repo use: `web/vitepress/scripts/developer-docs.mjs` — `yaml.safeLoad(...)` and `yaml.safeDump(..., { lineWidth: 96 })`. Docs build only; parsed YAML is in-repo trusted OpenAPI specs. Reachability is conditional, but the version must still leave the affected range.

### Fix

1. Upgrade the direct `js-yaml` to a fixed version. Preferred path: move to `js-yaml` 4.x (fixed line, e.g. 4.3.3 per the scan) and update `developer-docs.mjs` to the v4 API (`load` instead of `safeLoad`, `dump` instead of `safeDump`; default export shape changes). Stay on 3.15.3 only if v4 proves to break the docs build in a way that cannot be adapted in this small script — say so in the build report either way.
2. Cover the transitive copy: add a pnpm override in `web/vitepress/package.json` (`pnpm.overrides`, next to the existing `vite` override) so `gray-matter`'s `js-yaml` also resolves to the fixed version. Note gray-matter 4.0.3 was written against the js-yaml v3 API — verify Markdown/front-matter parsing still works after the override (docs build is the check). If forcing v4 through gray-matter breaks it, use a version-scoped override keeping gray-matter on the fixed 3.x line (3.15.3) while the direct dependency goes v4, or upgrade gray-matter if a compatible fixed release exists. Pick the smallest option that passes the build and leaves no `js-yaml@3.14.2` in the lockfile; record the choice.
3. Regenerate `web/vitepress/pnpm-lock.yaml` with pnpm (do not hand-edit the lockfile). After the change, no `js-yaml@3.14.2` (or any affected-range version) may remain anywhere in the lockfile — grep it.

### Acceptance

- `grep js-yaml web/vitepress/pnpm-lock.yaml` shows only fixed versions; no 3.14.2 anywhere.
- Docs build passes from a clean install: in `web/vitepress`, `pnpm install --frozen-lockfile` then `pnpm build` completes, and the generated developer-docs pages (schema index, runtime API groups from the OpenAPI specs) are produced unchanged in substance.
- Factory test command from `factory.toml` passes. No `never` paths touched; changes confined to `web/vitepress/` (`package.json`, `pnpm-lock.yaml`, `scripts/developer-docs.mjs` if the v4 path is taken).

### Out of scope

- Any system-package findings from the same scan (tailscale, openssh, gstreamer) — those are host packages waiting on Ubuntu backports, not this repository.
- VitePress/vue/wrangler upgrades beyond what the js-yaml override forces.
