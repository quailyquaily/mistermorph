---
branch: factory/FT325-moejs-runtime-memory-limit
---
# Upgrade moejs and add a per-script memory limit

## lyric · 2026-12-19
Upgrade Morph's moejs dependency and add a JavaScript runtime memory limit to the advanced system configuration. Default to **64 MiB per codemode invocation** (67,108,864 bytes). Keep the existing process-wide memory watcher as a separate safeguard.

### Requirements
- Upgrade to a suitable stable moejs version with `Options.MemoryLimit` (v0.1.1 is known to support it); account for the module path change to `github.com/MoeForge/moejs` and update affected modules.
- Add a configurable byte-valued field under codemode in advanced system settings, wired through all configuration and runtime layers, with a 64 MiB default. Validate values and document units, behavior and when changes take effect. Avoid silently disabling protection with invalid values.
- Apply the limit independently to each runtime. Correctly identify and report runtime memory-limit errors, including when interrupts race, and cancel outstanding tool calls when the script exceeds its limit. A limit hit in one invocation must not stop unrelated invocations.
- Keep the existing process-level watcher. Explain in the UI/docs that the runtime limit is approximate, excludes some host-side allocations such as tool results, and is not a hard cap on process memory.
- Cover default/configuration propagation and validation, normal workloads including processing large tool results, runtime limit and error reporting, cancellation of in-flight tools, and isolation between concurrent invocations. Run relevant Go and settings UI tests and check affected build targets.

### Investigation notes
cc tested 64 MiB as a starting point: retaining parsed 8 MiB results took roughly 32–48 MiB in its probe; more elaborate duplicate parsing can exceed the default. Its probe also found that existing interrupt handling can misreport a runtime memory limit as cancellation unless explicitly mapped. These are observations, not substitutes for tests against the implementation. An uncommitted experimental implementation exists at `/tmp/morph-moejs-memlimit`; it is optional reference material, not an accepted or reviewed solution.

## factory · 2026-12-19 20:28
Moved to backlog: the owner section signature lacks the required HH:MM time, so the item does not parse.
