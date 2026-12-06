# batch64-go-game-other-01

模块路径：`gsb/batch64-go-game-other-01`
包名：`task`
实现文件：`character_slot_registry.go`
用例目录：`tests/`

## 题面

账号栏位上的角色被删除后，立刻又建了一个同名角色，旧角色却在保留期内被恢复，导致同一账号同一栏位出现两个角色；另一些账号删除角色后栏位一直占着，保留期没有尽头，名称也被永久锁死。还有玩家用同一个创建请求重复提交，结果多占了一个栏位。需要确认的是删除、恢复和到期清理各自对栏位与名称的影响。需要在模块 `gsb/batch64-go-game-other-01` 的文件 `character_slot_registry.go` 中实现包名 `task`、核心类型 `CharacterSlotRegistry` 的角色栏位登记：栏位预算、名称唯一性、删除保留期、恢复窗口和请求去重。

公开接口：NewCharacterSlotRegistry(cfg CharacterSlotConfig) *CharacterSlotRegistry；Config() CharacterSlotConfig；SetFrame(frame int64) error；CreateCharacter(req CreateCharacterRequest) (Character, error)；DeleteCharacter(accountID string, slot int) (Character, error)；RestoreCharacter(accountID string, slot int) (Character, error)；FinalizeDeletions() int；CharacterAt(accountID string, slot int) (Character, bool)；NameOwner(name string) (string, int, bool)；NameAvailable(name string) bool；Stats() CharacterRegistryStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 帧号从零开始且只能前进，回退或负数返回 ErrFrameRegression；配置里的账号栏位上限、删除保留帧数与名称长度上限在构造时确定。
2. 创建请求的请求号、账号标识与名称都必须非空，名称按字符数不超过上限，栏位在零到栏位上限减一之间；违反分别返回 ErrInvalidRequest、ErrNameTooLong 或 ErrSlotOutOfRange。
3. 名称全局唯一，栏位在账号内唯一；创建同时占用栏位并登记名称，任一检查失败则两者都不写入，不留下半创建状态。
4. 创建请求按请求号去重：同一请求号与同一账号、栏位、名称返回首次创建的角色，不重复占用；同一请求号内容不同返回 ErrRequestConflict。
5. 删除只对活动角色生效；删除后角色进入固定帧数的保留期，状态为保留中，删除帧与恢复截止帧都写入角色。
6. 保留期内栏位仍被占用，不能用于创建新角色；名称仍登记在原账号下，不能被其他账号使用。
7. 恢复只对保留中角色生效；恢复后角色回到活动状态，不消耗新栏位，也不改变创建帧、名称和栏位。
8. 当前帧达到删除帧加保留帧数时保留期结束，此时恢复返回 ErrRetentionExpired；永久删除由 FinalizeDeletions 在当前帧统一裁决。
9. FinalizeDeletions 把已到期的保留角色转为永久删除并释放栏位与名称，返回本次永久删除的数量；未到期的角色继续保留，计数不变。
10. CharacterAt 返回活动或保留中的角色副本；NameOwner 返回名称当前归属的账号与栏位；NameAvailable 对空名、超长名和已登记名称都返回 false；Stats 汇总账号数、活动数、保留数、永久删除数与名称数。
11. 快照保留帧号、全部角色、名称登记、请求去重记录与永久删除计数；恢复后帧号、名称归属与请求去重继续有效；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：创建必须同时占用栏位与登记名称，任一失败两者都不写入（原子性）；同一请求号的并发创建只能产生一个角色并返回同一结果（并发/幂等）；删除、恢复与到期清理严格按保留期到期帧裁决，名称只在永久删除后释放（顺序/上限）；账号栏位、保留帧数与名称长度都有硬上限（上限/预算）。

请交回同一请求号重复创建的结果、删除保留期前后的栏位占用结论，以及到期清理释放出的栏位与名称数量。

## 运行方式

```bash
go test ./...
```
