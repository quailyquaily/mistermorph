# Models (`com.mistermorph.models`)

Built-in native TSX Console Canvas plugin (`canvas.surface: "nav"`) providing the interactive LLM price map and per-request cost estimator.

- Reads the active pricing catalog (including any configured `llm.pricing_file` override), context windows (`llm/model_context_windows.yaml`), and latest-generation flags (`llm/model_latest.yaml`) via `host.models.catalog()`.
- Can be toggled on or off in **Settings › Plugins** or with `morph plugins`.
