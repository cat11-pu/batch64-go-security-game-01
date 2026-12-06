# batch64-go-game-dev-11

模块路径：`gsb/batch64-go-game-dev-11`
包名：`task`
实现文件：`room_rule_compiler.go`
用例目录：`tests/`

## 题面

房间在对局准备阶段连续出现了两类异常：房主先后加入两个互斥的规则修饰符，生成的规则快照却同时包含两者；另一个房间在规则编译被拒后仍带着残缺草稿进入开局，席位数也被改写。规则编辑与规则冻结混在同一份可变状态里，导致同一个房间在不同时间读出不同规则。需要在模块 gsb/batch64-go-game-dev-11 的文件 room_rule_compiler.go 中实现包名 task、核心类型 RoomRuleCompiler 的房间规则编译：模板登记、草稿编辑、互斥裁决、规则快照与开局锁定。

公开接口：NewRoomRuleCompiler(cfg CompilerConfig) *RoomRuleCompiler；Config() CompilerConfig；RegisterTemplate(spec TemplateSpec) error；RetireModifier(templateID, modifierID string) error；CreateRoom(roomID string, seats int) error；ApplyTemplate(roomID, templateID string) error；AddModifier(roomID, modifierID string) error；RemoveModifier(roomID, modifierID string) error；Draft(roomID string) (Draft, bool)；Compile(roomID string) (RuleSnapshot, error)；Start(roomID string) error；SnapshotRules(roomID string) (RuleSnapshot, bool)；RestoreDraft(d Draft) error；Stats() CompilerStats。

需要落地的行为：
1. 模板登记要求模板标识、每个修饰符标识与互斥组非空，修饰符标识在模板内唯一；声明的修饰符数量不得超过 MaxModifiers，互斥组数量不得超过 MaxGroups；重复模板返回 ErrTemplateExists。
2. 房间登记要求房间标识非空，席位数在 1 到配置的 MaxSeats 之间，MaxSeats 非正表示不设上限；重复房间返回 ErrRoomExists。
3. 应用模板前房间与模板都必须存在，未知房间返回 ErrRoomNotFound、未知模板返回 ErrTemplateNotFound；应用成功后草稿进入编辑态、修饰符集合清空、席位保持原值。
4. 添加修饰符只接受模板当前声明的标识，否则返回 ErrModifierUnknown；同一标识重复添加视为成功且草稿中只保留一份。
5. 同一互斥组至多保留一个修饰符：加入与草稿中已有项同组的新项时，移出旧项并保留新项，被移出的项不进入草稿，也不留下可在稍后自动补位的记录。
6. 移除不在草稿中的修饰符返回 ErrModifierAbsent；移出后该组不再占用。
7. 被模板回收的修饰符不得再被加入草稿；已经留在草稿中的回收项不会立即消失，仍在编译时统一校验。
8. 编译要求房间已应用模板且草稿非空，否则分别返回 ErrNoTemplate 与 ErrDraftEmpty；编译通过后版本从 1 开始递增，快照中的修饰符按标识升序冻结。
9. 已生成的快照不随草稿变化；再次编译产生新版本，先前返回的快照内容始终保持原样。
10. 编译发现未知修饰符、同组冲突或数量超过模板上限时，整房回到应用模板前的状态（无模板、空草稿），席位保持不变，并计入回退次数；回退目标不是上一次成功编译的快照。
11. 开局要求先有成功快照，否则返回 ErrNoSnapshot；开局后快照锁定、草稿阶段转为已开局，再次开局返回 ErrRoomStarted；开局后草稿仍可查看，但对草稿的任何修改都不影响已生成的快照。
12. 草稿恢复只针对已存在的房间，且模板必须存在；只恢复模板与修饰符，不改变席位；恢复载荷的房间标识为空返回 ErrInvalidRequest。Stats 返回模板数、房间数、持有快照的房间数、已开局房间数与回退次数。

硬约束：同组连续应用与并发添加只能留下一个修饰符，快照与草稿的更新必须原子（并发/原子）；编译成功生成完整快照、失败整房回退到应用模板前而不是旧快照（快照/恢复）；同组裁决只看应用次序，快照修饰符按标识升序，结果与添加顺序无关（顺序/确定性）；单模板修饰符数量与互斥组数量受上限约束（上限/预算）。

请交回同组连续应用后的草稿内容、编译失败后的房间阶段与再次编译的返回，以及并发添加同组修饰符后的唯一保留项。

## 运行方式

```bash
go test ./...
```
