# Web Reader (`com.mistermorph.web-reader`)

Built-in web-reader plugin (`reader.js`) invoked by `url_fetch` while preserving all kernel Network Guard, Required Proxy, and output redaction policies:

- **WeChat Public-Account Articles (`mp.weixin.qq.com/s`)**: sets a desktop browser `User-Agent` and parses `#js_content` HTML into clean Markdown with `title`, `channel`, `published_at`, `description`, and `cover_image`.
- **Social & Rich-Web Markdown Readers**: routes allowlisted social, video, and public AI-share links through `defuddle.md` and `r.jina.ai` with automatic direct-fetch fallback.
