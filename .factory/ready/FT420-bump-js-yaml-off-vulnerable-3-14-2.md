---
branch: factory/FT420-bump-js-yaml-off-vulnerable-3-14-2
round: 1
---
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

## factory · plan · 2027-01-02 12:00
Behaviour:
1. Clean install in web/vitepress succeeds with new lockfile (pnpm install --frozen-lockfile).
2. pnpm build (node scripts/developer-docs.mjs && vitepress build docs) completes; generated pages produced, substantively unchanged.
3. Error case: if forcing js-yaml v4 onto gray-matter breaks front-matter parsing, fall back to scoped override: direct v4 + gray-matter 3.15.3, or all-fixed-3.15.3 if v4 also breaks developer-docs.mjs — whatever passes, with no 3.14.2 left. Record choice in report.
4. First-run: no runtime behaviour change; docs build only.

Design:
- State owner: pnpm resolution only. package.json owns direct version + pnpm.overrides; lockfile is generated output, never hand-edited.
- Module boundary: only web/vitepress/ changes. developer-docs.mjs adapts to v4 API if taken: import yaml from 'js-yaml' still works in v4 (default export has load/dump); safeLoad->load, safeDump->dump. Check for any other safe* uses.
- Invariants: no js-yaml@3.14.2 (or affected-range) anywhere in lockfile; YAML load/dump output for the two OpenAPI specs substantively unchanged; gray-matter front-matter parsing intact (proven by vitepress build consuming docs).

Scope:
- In: web/vitepress/package.json, web/vitepress/pnpm-lock.yaml, web/vitepress/scripts/developer-docs.mjs (v4 API only).
- Out: VitePress/vue/wrangler upgrades, any Go code, never paths listed in factory.toml.

Decisions:
- Preferred v4 direct + smallest override that passes docs build (try v4-for-gray-matter first; scoped split if it breaks). Fixed line per scan: v4 4.3.3-class or 3.15.3 for v3 consumers. Take latest fixed patch available from registry at build time within those lines, pin exactly as repo style (direct dep currently exact 3.14.2).
- Do not upgrade gray-matter unless needed for a fix and compatible; note if taken.

Checking:
- grep -n js-yaml web/vitepress/pnpm-lock.yaml (no 3.14.2, no affected).
- In web/vitepress: clean install, pnpm install --frozen-lockfile, pnpm build. Check git status — do not commit unintended generated output; only commit package.json/lockfile/mjs.
- Factory test from repo root: test -z "$(gofmt -l .)" && go vet ./... && go test ./...
- Scripted tests get throwaway HOME absolute path (factory rule).

## factory · 2027-01-02 12:13
Built on factory/FT420-bump-js-yaml-off-vulnerable-3-14-2 at cdc3d7b30 (fix(deps): bump js-yaml off vulnerable 3.14.2 in VitePress docs). Changes confined to web/vitepress/package.json, web/vitepress/pnpm-lock.yaml, web/vitepress/scripts/developer-docs.mjs.

Decisions taken: direct js-yaml 3.14.2 -> 4.4.1 (v4 line, latest fixed patch at build time) and developer-docs.mjs migrated safeLoad/safeDump -> load/dump. Forcing v4 onto gray-matter@4.0.3 was tried first and failed: vitepress build via vitepress-plugin-llms -> gray-matter/lib/engines.js binds yaml.safeLoad/safeDump, removed in js-yaml 4 (Error: Function yaml.safeLoad is removed in js-yaml 4). gray-matter@4.0.3 is the latest published, so no upgrade path. Used version-scoped pnpm override "js-yaml@<4": "3.16.1" (latest fixed 3.x, superseding 3.15.3) so gray-matter keeps the v3 API on a fixed version while the direct dep is v4. Lockfile regenerated with pnpm 10.17.1, not hand-edited.

Installs: project deps only (js-yaml@4.4.1 direct, js-yaml@3.16.1 via override, both pinned in package.json/lockfile). No unpinned/user-level/system installs.

Tests: grep js-yaml pnpm-lock.yaml shows only js-yaml@3.16.1 and js-yaml@4.4.1; no 3.14.2 anywhere; pnpm audit 0 js-yaml advisories. Clean install (node_modules removed) pnpm install --frozen-lockfile + pnpm build passed (66 markdown pages + llms.txt/llms-full.txt), also under throwaway HOME. Generated-docs parity vs 3.14.2 baseline: 39/50 files byte-identical, remaining 11 runtime-api pages differ only in YAML 1.2 plain-scalar quoting; all fenced YAML blocks deep-equal semantically. Factory test (gofmt clean, go vet, go test ./...) passed in manager verification (GOTOOLCHAIN=auto for go 1.27.5 toolchain).

Not checked: live Cloudflare Pages deployment (out of scope).


## factory · review · 2027-01-02 12:20
head: cdc3d7b30b877f624727b36482265f9a805bee73
verdict: pass
notes:
- [P3] web/vitepress/pnpm-lock.yaml:1: pnpm audit still reports 30 other dependency advisories, all pre-existing on master (baseline 35, branch 30; the 5 removed are the js-yaml ones). No new advisory introduced; out of scope for this item.
Reviewer (Codex) independently verified: diff confined to web/vitepress/package.json, pnpm-lock.yaml, scripts/developer-docs.mjs; no never paths. Direct js-yaml 4.4.1 exact-pinned; gray-matter@4.0.3 resolves js-yaml 3.16.1 via scoped override js-yaml@<4 (pnpm why confirms; gray-matter engines.js still binds v3 safeLoad/safeDump, so keeping it on fixed v3 is correct). GHSA-2xrw-5p2q-h55j affected ranges >=3.0.0 <3.15.3 and >=4.0.0 <4.3.3 — both pinned versions fixed and latest in their lines. Lockfile grep shows only js-yaml@3.16.1 and js-yaml@4.4.1, no 3.14.2; lockfile regenerated independently with pnpm 10.17.1 byte-identical to committed. developer-docs.mjs load/dump migration preserves lineWidth:96, no remaining safeLoad/safeDump in web/vitepress. Clean pnpm install --frozen-lockfile + pnpm build passed (also Node 22 re-verified), exercising gray-matter front-matter and vitepress-plugin-llms over 66 markdown files. Generated parity vs master reproduced: 39/50 byte-identical, 11 runtime-api pages differ only in YAML plain-scalar quoting; all 241 fenced YAML blocks deep-equal semantically under both js-yaml versions, front-matter/llms.txt/public downloads identical — unchanged in substance. Factory test passed (gofmt clean, go vet, go test ./... 179 packages, GOTOOLCHAIN=auto go1.27.5). Reviewer corepack auto-downloaded pnpm 12.31.0 into TMPDIR cache only, not used for acceptance and not a reportable install; no files changed, worktree clean, nothing written outside worktree/TMPDIR. Not checked: live Cloudflare Pages deployment (out of scope).
