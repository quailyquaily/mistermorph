# Topic list load size, hide "load old" button, drop composer disclaimer

## lyric · 2026-12-13 06:22
morph fix，合并为一个任务处理以下三点：

1. topic 中每次默认加载的 tasks 数量缩减到现在的一半。
2. 对于明显不存在更多 topics 的情况（比如本次加载数量小于请求加载的最大数量），topics 列表不需显示 "load old topic" 按钮。
3. 去掉 AI composer 下面的文案 "XXX can make mistakes..."，对应的空间可以释放，不过移动端依然要留出合适的空间给 safe area。
