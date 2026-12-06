# batch64-go-game-dev-19

模块路径：`gsb/batch64-go-game-dev-19`
包名：`task`
实现文件：`input_redundancy_filler.go`
用例目录：`tests/`

## 题面

对端输入在传输中丢帧时，接收端要么用空输入占位继续推进，要么直接跳过缺失帧，导致回放与判定在不同机器上分叉；同一帧收到多份拷贝时先后覆盖关系不明确，本地确认之后旧拷贝又把已确认内容改掉；缺口长时间无法填补时帧门既不阻塞也不上报，补齐后也无法从缺口帧继续。需要在模块 gsb/batch64-go-game-dev-19 的文件 input_redundancy_filler.go 中，以包名 task 实现核心类型 InputRedundancyFiller，负责冗余拷贝归并、缺口填补、确认水位与帧门阻塞。

公开接口：NewInputRedundancyFiller(cfg InputConfig) (*InputRedundancyFiller, error)；Config() InputConfig；Receive(packet InputPacket) error；FrameAt(frame int) (FrameInput, bool)；Confirm(frame int) error；Consume() (FrameInput, error)；GateStatus() GateStatus；Reports() []GapReport；Stats() InputStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 冗余窗口、单包最大拷贝数与最大缺口上报数都必须至少为一；不合法返回 ErrInvalidConfig，合法配置可用 Config 原样取回。
2. Receive 要求包帧号至少为一、拷贝数在一到单包上限之间，每份拷贝的帧号必须在包帧号向前冗余窗口内且至少为一，序号不得为负；任一拷贝不合法整包返回 ErrBadPacket，不写入任何帧。
3. 同一帧收到多份拷贝时取帧内序号最大的那份；序号相同保留先到内容，新帧内容按包内顺序写入。
4. 帧尚未被本地确认时，更高序号的拷贝可以覆盖其内容与来源序号；更低或相同序号的拷贝不覆盖，也不改变任何计数。
5. 本地确认从下一帧开始逐帧连续推进：确认帧必须大于当前水位，且水位之后到确认帧之间的每一帧都已填补，否则返回 ErrFrameNotReady；确认帧不大于水位返回 ErrWatermarkStale。
6. 确认成功后水位前进到该帧，水位以内的帧标记为已确认；确认水位只前进，不回退，已确认帧的内容保持确认时的值。
7. Consume 按帧号从小到大取出一帧并推进下一帧；下一帧已填补时直接返回内容，不要求先确认。
8. 下一帧未填补但已经收到更大帧号的数据时，帧门阻塞并返回 ErrGateBlocked，缺口帧号写入上报记录；未收到任何更大帧号数据时返回 ErrNoInput。
9. 阻塞期间不推进下一帧，也不用空内容占位；缺口帧被后来的拷贝按帧号填补后，下一次 Consume 从该缺口帧继续。
10. 同一次阻塞只产生一条上报记录，记录包含缺口帧号；帧门重新打开后清除当前阻塞标记，上报历史保留。
11. Stats 返回已收到帧数、已确认帧数、确认水位、下一帧、缺口上报数与累计取帧数；GateStatus 返回下一帧、是否阻塞、缺口帧号与上报条数。
12. 快照保存全部已收帧的内容与来源序号、确认水位、下一帧、阻塞状态与上报历史；恢复后水位与下一帧必须延续，不得重新起算或重复取帧；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：一次 Receive 同时写入该包的全部拷贝，任一拷贝校验失败则整包不生效（原子性）；同一帧按帧内序号取最大，确认水位只前进，重复拷贝不累计（幂等/顺序）；冗余窗口、单包拷贝数与上报条数都是硬上限，超出必须失败关闭或丢弃（上限/预算）；归并结果只由帧号与帧内序号决定，同一组包的最终内容与到达顺序无关（确定性）。

请交回中间帧缺失时的阻塞帧号、同一帧多份拷贝的最终序号，以及确认水位前后的取帧顺序。

## 运行方式

```bash
go test ./...
```
