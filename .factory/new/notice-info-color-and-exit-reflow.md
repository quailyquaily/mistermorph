# Notice polish: distinct info color, smooth exit reflow

## lyric · 2026-12-13 12:10
可以。加到 new/

Toast（notice）的两项遗留：

1. 颜色区分：方括号标签去掉后，颜色成了唯一的类型信号。Bunkō 主题里 info 和 success 完全同色（#1fe5ff），Midnight 里 info 和 warning 都是金色很难分。把 info 改用各主题现有的、可区分的色。
2. 退场过渡：一条 notice 消失后，其余条目直接跳位；补上平滑的位移动画（reduced-motion 下不变）。

依赖：notice 状态行实现在 toast-redesign 分支（origin/toast-redesign，尚未合入 master），本项从该分支起步。
