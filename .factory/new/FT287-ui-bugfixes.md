# UI fixes batch: tags copy, settings transition ghost, jobs add button, composer send icon

## lyric · 2026-12-13 06:09
以下四件事合并为一个任务处理：

1. 去掉文案 "No tags yet. Add them in a topic's Topic panel ..."
2. 移动端 Settings 进入某些子页面过程中，settings 列表的滚动条残影会在 transition 过程中出现在页面中部。怀疑是子页面缺少背景色或者 transition 时 z 轴设置问题。因为以前从 topic 列表到 topic 详情页面的切换也出现过类似的问题。
3. 桌面端 jobs 页面的添加按钮和别的页面的添加按钮样式不一致。
4. ai composer 中，发送按钮的图标不需要根据状态发生位移，始终保持在中部即可。
