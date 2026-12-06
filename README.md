# batch64-go-safety-net-05

模块路径：`gsb/batch64-go-safety-net-05`
包名：`task`
实现文件：`search_domain_plan.go`
核心类型：`SearchDomainPlan`
用例目录：`tests/`

## 题面

<!-- PROMPT:BEGIN -->
域名解析的搜索列表策略在服务发现切换后失效，候选名顺序错乱：原始名已经含够多点号，解析器仍先拼搜索域，导致内部短名被解析到错误的后缀；搜索域列表为空时生成了一个以根点结尾的空候选，查询被拒绝后整个解析被当成名字不存在；同一个候选因为重复拼接被查询两次，查询预算提前耗尽，最后一个绝对名根本没有机会尝试。审计时只能看到最终结论，无法判断搜索列表展开顺序与预算用在了哪些候选上，也无法确认某个候选是否真的被查过。需要在模块 `gsb/batch64-go-safety-net-05` 的文件 `search_domain_plan.go` 中实现包名 `task`、核心类型 `SearchDomainPlan` 的候选名规划：按点号阈值与搜索域列表展开有序候选、逐个记录查询结果、用候选上限与查询预算约束展开。

公开接口：NewSearchDomainPlan(cfg PlanConfig) (*SearchDomainPlan, error)；Config() PlanConfig；Begin(original string) (Plan, error)；Next() (Candidate, bool)；Record(name string, outcome Outcome) (Resolution, error)；Resolution() Resolution；Pending() int；Stats() PlanStats；Abandon() error；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 配置要求 Ndots 不小于零、MaxCandidates 与 MaxQueries 都不小于一，否则构造返回 ErrInvalidConfig。
2. 原始名不得为空白，否则 Begin 返回 ErrInvalidName；已有未结束的解析时再次 Begin 返回 ErrRequestInProgress；上一轮结束后允许开始新请求，计数继续累计；进行中的解析可以用 Abandon 结束为未决。
3. 点号数只统计原始名中的点号，结尾的根点不计入；点号数达到阈值时绝对名候选排在最前，低于阈值时搜索域候选在前。
4. 搜索域候选由原始名与搜索域拼接，绝对名候选不带搜索域；每个候选都要记录是否为绝对名。
5. 搜索域列表为空时只生成绝对名一个候选，不得生成空名候选。
6. 原始名以根点结尾时只按绝对名查询，不得再拼搜索域。
7. 候选序列按顺序去重，同一候选名只出现一次，重复出现不得再次计入查询预算。
8. Next 按顺序返回尚未查询的候选；记录结果时必须与下一个候选同名，否则返回 ErrUnexpectedCandidate 且不消耗预算。
9. 命中任一候选立即结束并记录命中名；绝对名候选命中同样直接结束。
10. 权威否定立即结束为名字不存在；非权威否定与临时失败都不得当成否定，必须继续下一个候选；所有候选耗尽仍无命中或权威否定时结论为未决。
11. 查询次数达到 MaxQueries 而仍有候选时停止并返回未决，不得继续拼接；候选数量超过 MaxCandidates 时只保留前 MaxCandidates 个。
12. Stats 累计请求数、查询数、命中数、权威否定数、未决数与临时失败数；Pending 返回当前计划中尚未查询的候选数。

硬约束：候选顺序必须确定，记录结果只能按候选序列推进，乱序结果不得消耗预算（确定性/顺序）；候选上限与查询预算必须同时生效，超出即停止而不是继续拼接（上限/预算）；原始名、点号数、候选序列、游标、结论与计数必须随快照往返，恢复后从原游标继续（快照/恢复）；同一候选只能查询一次，重复候选只占一个预算（幂等）。

请交回点号达到阈值时的候选顺序、预算耗尽时的未决结论与剩余候选数，以及临时失败后继续查询的候选名。
<!-- PROMPT:END -->

## 运行方式

```bash
go test ./...
```
