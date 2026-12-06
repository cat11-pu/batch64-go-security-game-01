# batch64-go-safety-auth-12

模块路径：`gsb/batch64-go-safety-auth-12`
包名：`task`
实现文件：`ws_policy_intersection.go`
用例目录：`tests/`

## 题面

双方策略文档各自给出若干替代，每个替代是一组断言；合并时却出现了单方追加的断言、必选断言被静默丢弃，以及同一对文档两次得到不同替代的结果。调用方无法判断最终采用的是哪一组约束，也无法解释为什么两个等价替代会得到不同结果。需要在 gsb/batch64-go-safety-auth-12 的 ws_policy_intersection.go 中实现包名 task、核心类型 WsPolicyIntersection，负责登记已知断言、解析双方策略文档、求替代交集并按强度选择唯一替代。

公开接口：NewWsPolicyIntersection(cfg PolicyConfig) *WsPolicyIntersection；Config() PolicyConfig；RegisterAssertion(name string, strength int) error；KnownAssertions() []string；ParsePolicy(name string, alternatives []Alternative) (*PolicyDocument, error)；Document(name string) (PolicyDocument, bool)；DropDocument(name string) error；Intersect(policyA, policyB string) (IntersectionResult, error)；Candidates(policyA, policyB string) ([]IntersectionResult, error)；Stats() WsPolicyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterAssertion 要求名称非空、强度非负，重复登记返回 ErrAssertionRegistered；KnownAssertions 按名称升序返回。
2. ParsePolicy 要求文档名非空且未登记，重复返回 ErrDocumentExists；替代列表为空返回 ErrEmptyPolicy；替代名为空或同一文档内重复返回 ErrInvalidPolicy；断言名称为空或参数键为空返回 ErrInvalidPolicy。
3. PolicyConfig.MaxAlternatives 与 MaxAssertions 分别限制单文档替代数与单替代断言数；超过返回 ErrPolicyBudget 且不登记文档；非正上限表示不限制。
4. 每个替代在使用前先检查必选断言是否全部已登记；存在未登记必选断言的替代不可用，不参与交集；未登记的可选断言只是被忽略，不得使替代不可用。
5. 对双方每一对可用替代求交集：只有名称相同且参数完全相等的断言才进入交集；同名但参数不同的断言不进入交集，若该断言在任一方为必选，则这一对替代不可用；一方缺失的可选断言不使这一对替代不可用。
6. 交集为空的替代对不产生候选；所有替代对都不可用或交集为空时返回 ErrEmptyIntersection；文档不存在返回 ErrPolicyNotFound。
7. 候选的强度为交集中各断言登记强度之和；同一替代内重复出现的同名断言只计一次，不重复累加。
8. 选择候选时先比强度，强度高者胜；强度相同比交集断言数量，数量多者胜；仍相同则按双方文档中替代的登记顺序取第一个，不得按不确定顺序选择。
9. 结果替代的断言集合就是交集本身，不得加入任何单方断言；断言参数按原值带出，不能只取部分键；任一方的必选标记在交集中保留为必选。
10. Candidates 返回所有可用候选，按选择优先级排序；Intersect 返回其中第一个；两者对同一对文档必须给出完全一致的首选结果。
11. Stats 报告文档数、替代数、断言数、已知断言数、交集调用次数与失败次数；DropDocument 删除未知文档返回 ErrDocumentNotFound。
12. 快照必须保留文档名、替代顺序、断言顺序、参数、已知断言及其强度；恢复后同一对文档的首选结果与恢复前一致。Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot，且现有内容不变。

硬约束：交集只能由双方共同断言组成，任何单方追加都必须被排除（确定性/顺序）；未知必选断言与参数不一致必须失败关闭（失败关闭）；替代顺序与断言顺序必须随快照往返，恢复后首选结果不得改变（快照/恢复）；单文档替代数与单替代断言数受配置上限约束（上限/预算）。

请交回双方无共同替代时的失败结论、参数不一致替代对的排除结果，以及多候选同强度时的首选顺序。

## 运行方式

```bash
go test ./...
```
