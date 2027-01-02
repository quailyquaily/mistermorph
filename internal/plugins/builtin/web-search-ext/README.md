# Web Search Providers (`com.mistermorph.web-search-ext`)

Built-in search provider extension plugin supporting optional API keys for **Tavily**, **Brave Search**, **Exa API**, and **Serper (Google)**:

- When one or more provider API keys are configured in **Settings › Plugins › Web Search Providers**, standard `web_search` calls automatically prioritize those providers in `provider_order`.
- Also exposes an `on_demand` tool (`plugin_web-search-ext__search`) supporting `provider`, `include_domains`, `exclude_domains`, `days`, and `search_depth`.
