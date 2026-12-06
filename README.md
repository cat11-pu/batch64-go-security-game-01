# batch64-go-game-dev-12

模块路径：`gsb/batch64-go-game-dev-12`
包名：`task`
实现文件：`save_shard_verifier.go`
用例目录：`tests/`

## 题面

存档在加载时出现了三种相互矛盾的结果：一份存档的单个分片内容被改写，加载端却直接判定整份存档不可用；另一份存档有连续两片损坏，加载端替换了其中一片后仍把存档标记为可加载；还有一份存档修复完成后，隔离区里的旧分片被下一次写入覆盖，检查时找不到原始记录。需要在模块 gsb/batch64-go-game-dev-12 的文件 save_shard_verifier.go 中实现包名 task、核心类型 SaveShardVerifier 的存档分片校验与冗余修复：分片切分、逐片摘要、隔离区、冗余替换与整份复校。

公开接口：NewSaveShardVerifier(cfg VerifierConfig) *SaveShardVerifier；Config() VerifierConfig；WriteSave(saveID string, data []byte) (SaveLayout, error)；ShardCount(saveID string) (int, error)；Shard(saveID string, index int) (Shard, bool)；PutShard(saveID string, shard Shard) error；Export(saveID string) ([]Shard, error)；Verify(saveID string) (VerifyReport, error)；LoadSave(saveID string) ([]byte, error)；SaveStatus(saveID string) (SaveStatus, error)；QuarantineShards(saveID string) []Shard；Stats() VerifierStats；DigestOf(data []byte) string。

需要落地的行为：
1. 写入存档要求存档标识非空、内容非空，重复标识返回 ErrSaveExists；内容按 MaxShardSize 切成有序分片，最后一片可以短于上限。
2. 每片写入时计算内容摘要并记录分片序号，摘要只由该片内容决定；冗余份数为配置值，每份冗余分片保存与主分片同序号、同内容、同摘要的副本。
3. 未设置分片大小、冗余份数、连续损坏上限时，分别按 64 字节、1 份、1 片生效。
4. 分片访问越界返回 false，未知存档返回 ErrSaveNotFound；PutShard 的序号超出范围返回 ErrInvalidShard；导出只返回主分片并按序号升序排列。
5. 校验按序号逐片进行，摘要不符或序号缺口都算损坏；损坏分片移入隔离区后，从同序号的冗余副本中取第一份摘要正确的替换主分片。
6. 冗余副本本身摘要不符时继续检查下一份，所有副本都不可用才把该序号视为无法替换。
7. 替换完成后必须重新校验整份存档；复校不通过时撤销本次全部替换，主分片保持校验前的内容。
8. 连续损坏的分片数超过 MaxConsecutive 时，整份存档判为不可恢复，主分片不做任何替换，隔离区保留损坏分片供检查。
9. 被判不可恢复的存档再次加载返回 ErrUnrecoverable；从未校验或校验后又被改写的主分片，加载返回 ErrNotVerified。
10. 校验通过后 LoadSave 才按序号拼接主分片返回原始内容；写入或 PutShard 之后状态回到未校验。
11. 隔离区中的分片不参与后续写入，也不被后续主分片覆盖，并保留原始序号与摘要；修复成功后隔离区不清空，本次损坏分片继续保留。
12. SaveStatus 返回分片数、冗余份数、是否可加载、隔离区条数与累计修复片数；Stats 返回存档数、主分片总数、隔离区总条数、累计修复片数与不可恢复次数。

硬约束：一次修复要么替换全部损坏分片并复校通过，要么整份存档保持修复前的主分片内容（原子性）；分片按序号校验，序号缺口与摘要失败同等对待，冗余替换只取同序号副本（顺序）；连续损坏分片数与冗余份数受上限约束，超过上限立即判不可恢复（上限/预算）；同一存档的并发校验只能产生一份一致的修复结果与隔离区记录（并发/原子）。

请交回单个分片被改写后的修复结果与加载内容、连续损坏超过上限时的返回与主分片状态，以及修复后隔离区的条数与摘要。

## 运行方式

```bash
go test ./...
```
