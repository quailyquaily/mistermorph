# Remove the calendar view from jobs

## lyric · 2026-12-13 06:12
jobs 里 calendar 视图是多余的，不再需要支持 calendar 视图。可以去掉这部分代码实现。

- 删除 jobs 页面中 calendar 视图的全部代码实现（组件、状态、切换逻辑）
- 移除对应的视图切换入口/选项
- 确认其余视图不受影响，构建与现有测试通过
