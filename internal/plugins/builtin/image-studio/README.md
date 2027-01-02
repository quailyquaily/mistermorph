# Image Studio (`com.mistermorph.image-studio`)

Built-in image generation and editing plugin (`image_generate`, `image_edit`) plus Native TSX Console workbench and visual gallery (`canvas.surface: "both"`):

- Works standalone from Console navigation and docked beside chat: direct Canvas actions (`generate`, `edit`, `preview`, `refresh`, `clear_history`) invoke `host.image` immediately and update the visual gallery without requiring an active chat turn (`generate_in_chat` / `edit_in_chat` remain available for chat-turn delegation).
- Reuses the runtime's LLM image profile (`llm.routes.image`, or an optional `profile` name from `llm.profiles` configured on this plugin) via `host.image` without duplicating API keys.
- Renders bounded JPEG thumbnail data URLs (`<= 320px`) across the gallery with on-demand large previews (`<= 1024px`) for the selected item, `pathroots` confinement (`file_cache_dir` / `workspace_dir`), graceful `"File removed from disk"` placeholders, and parent lineage tracking.
