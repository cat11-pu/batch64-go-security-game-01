# batch64-go-game-av-05

模块路径：`gsb/batch64-go-game-av-05`
包名：`task`
实现文件：`subtitle_line_balancer.go`
用例目录：`tests/`

## 题面

字幕条目在两种素材上出了问题：一句二十个字的中文字幕被断成十二加八，右侧只剩八个字，换行处出现大段空白；另一句阅读速率明显超出上限，被拆开后其中一条的显示时长不足零点二秒，读完第一条第二条已经消失。需要在模块 `gsb/batch64-go-game-av-05` 的文件 `subtitle_line_balancer.go` 中实现包名 `task`、核心类型 `SubtitleLineBalancer` 的字幕断行与阅读速率处理，涵盖文本登记、断行点提取、行宽平衡、速率校验、溢出拆分、时长分摊与封存。

公开接口：NewSubtitleLineBalancer(cfg BalancerConfig) (*SubtitleLineBalancer, error)；Config() BalancerConfig；AddCue(cueID string, text string, durationMs int) error；Balance(cueID string) (CueResult, error)；Result(cueID string) (CueResult, bool)；Results() []CueResult；RemoveCue(cueID string) error；Stats() BalancerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 行宽上限、阅读速率上限与最短显示时长必须为正，单条最大行数只能是一或二，最大条数至少为一；不满足返回 ErrInvalidConfig。
2. 条目标识去空白后不得为空，否则返回 ErrInvalidCue；文本去空白后不得为空，否则返回 ErrInvalidText；显示时长非正返回 ErrInvalidDuration；重复登记返回 ErrCueExists。
3. 断行点取空白处与标点之后；标点保留在前一行行尾，任何一行都不得以标点开头；单字不得单独成行。
4. 文本不超过行宽且允许两行时保持一行；超过行宽时在行宽内选择使两侧行宽差最小的断行点，差值相等取靠前的断行点。
5. 没有任何可行断行点时整条保留为一行并标记溢出；最大行数为一的条目不做断行，同样按行宽标记溢出。
6. 阅读速率按每行字符数乘一千再除以显示时长取整，取最长一行的速率作为该条速率；速率恰好等于上限不算超速。
7. 速率超过上限时，在有断行点的情况下优先在该点把该条拆成两条，拆出的每条再各自断行。
8. 拆分后的时长按字符占比分摊，先算前一条的时长，后一条取剩余时长；字符数按去空白后的字符计。
9. 拆分仅在最大条数至少为二且拆出的每条都不短于最短显示时长时成立；任一条件不满足则放弃拆分，整条保留并标记超速。
10. 拆分成功后结果标记为已拆分，拆出的每条只校验最短显示时长与条数上限，不再按原速率上限检查；每条包含文本、行、显示时长与速率。
11. 同一文本、同一行宽与同一速率上限产生相同的断行与拆分结果；Result 返回最近一次处理结果，Results 按登记顺序返回，RemoveCue 移除条目与结果；对未登记条目调用 Balance、RemoveCue 返回 ErrCueNotFound。
12. Stats 返回条目数、已处理条目数、拆分条目数与超速条目数；快照保留条目、顺序与结果，恢复后继续可用。

硬约束：同一文本与同一约束产生相同断行、拆分与时长分摊，平局取靠前的断行点（确定性/顺序）；单条最大行数与最大条数各有硬上限，超限整条保留并标记超速（上限/预算）；一条字幕的断行、拆分与时长分摊整体提交，查询方看不到已拆成两条但时长未分摊的中间态（原子性）。

请交回二十字文本的断行位置与两侧字数、超速条目的拆分时长，以及没有可行断行点时该条的溢出标记。

## 运行方式

```bash
go test ./...
```
