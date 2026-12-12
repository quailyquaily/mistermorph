# Remove rtk support: bash rewrite code, option and config

## lyric · 2026-12-13 06:10
morph 不需要再继续支持 rtk，因此可以去掉 rtk 的支持代码，并且去掉 rtk 的选项和配置。

## scope (verified against origin/master)
rtk 在 morph 里的落点就是 bash rewrite 机制（`tools.bash.rewrite.enabled` / `tools.bash.rewrite.binary`，rtk 是其示例 binary）：
- `tools/builtin/bash.go`: `BashRewriteConfig`、`Rewrite` 字段、`rewriteInvocation()`
- `tools/builtin/bash_test.go`: `installFakeRTK` 及相关 rewrite 测试
- `assets/config/config.example.yaml`: `tools.bash.rewrite` 配置段及 rtk 注释示例
- `web/console-nsh/lib/core/config-field-groups.js`: `tools.bash.rewrite.binary` 设置项（placeholder "rtk"）及其 enabled 开关行
- `docs/tools.md`: rewrite 说明段落
删除整套 rewrite 机制（不是只删 rtk 字样），并清理 config 结构体/schema 中对应字段，确保旧 config 里残留的 `tools.bash.rewrite` 不会导致加载报错（按现有 unknown-field 处理方式静默忽略即可，需核实）。
