# Image Studio (`com.mistermorph.image-studio`)

Built-in image generation and editing plugin (`image_generate`, `image_edit`) plus Native TSX Console gallery (`canvas.surface: "both"`):

- Reuses the runtime's LLM image profile (`llm.routes.image`, or an optional `profile` name from `llm.profiles` configured on this plugin) via `host.image` without duplicating API keys.
- Preserves intent-based schema gating, 16-turn session retention, `file_cache_dir` / `workspace_dir` sandbox confinement, and `imagesession` active-image lineage.
