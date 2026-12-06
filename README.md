# batch64-go-game-dev-09

模块路径：`gsb/batch64-go-game-dev-09`
包名：`task`
实现文件：`fold_forge_warden.go`
用例目录：`tests/`

## 题面

锻造台在连续折叠后给出了错误的成品：坯料层数翻倍了，但碳含量没有按每次折叠扣减；碳含量已经低于下限的坯料仍能继续折叠；成型后很久才淬火的成品与窗口内淬火的成品阶位相同；折叠到一半取消后，返还的坯料把已经损耗的碳含量又补了回来；同一坯料重复折叠时层数与碳含量的变化也无法复现。需要在模块 gsb/batch64-go-game-dev-09 的文件 fold_forge_warden.go 中实现包名 task、核心类型 FoldForgeWarden 的折叠锻造看护：坯料建立、逐次折叠、碳含量损耗、成型、淬火窗口定阶、超窗降阶与取消返还。

公开接口：NewFoldForgeWarden(cfg ForgeConfig) *FoldForgeWarden；Config() ForgeConfig；Forge(billetID string, layers, carbon int) (Billet, error)；Fold(billetID string) (Billet, error)；Form(billetID string, frame int) (Billet, error)；Quench(billetID string, frame int) (QuenchResult, error)；Cancel(billetID string) (Refund, error)；BilletStatus(billetID string) (Billet, bool)；Stats() ForgeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. Forge 要求坯料标识非空且不重复、初始层数在 1 到 MaxLayers 之间、初始碳含量不低于 CarbonFloor；否则返回 ErrInvalidInput 或 ErrBilletExists。
2. 新建坯料处于折叠中状态，折叠次数为 0。
3. 每次折叠同时写入层数翻倍、碳含量减去 CarbonPerFold、折叠次数加一；折叠次数超过 FoldLimit 返回 ErrFoldLimit，层数翻倍后超过 MaxLayers 返回 ErrLayerLimit，两者都不改变坯料。
4. 折叠前碳含量低于 CarbonFloor 的坯料为报废状态，折叠与成型都返回 ErrScrapped。
5. 折叠后碳含量低于 CarbonFloor 时坯料报废，本次折叠的层数与折叠次数仍然写入，之后不可再折叠或成型。
6. 折叠只能逐次进行；已成型、已淬火、已取消或已报废的坯料再折叠返回 ErrInvalidState。
7. Form 要求坯料处于折叠中且至少折叠过一次（否则 ErrNoFolds），成型时记录传入帧号并进入待淬火状态。
8. Quench 只能在待淬火状态执行一次；状态不符返回 ErrNotFormed，已经淬火返回 ErrAlreadyQuenched。
9. 淬火阶位只由成型时的层数与碳含量决定：层数越多、碳含量越高，阶位不降低；相同层数与碳含量的两次淬火阶位相同。
10. 从成型帧开始，经过帧数不超过 QuenchWindowFrames 的淬火算窗口内；超过窗口的淬火在相同层数与碳含量下比窗口内低一阶，且不因超出帧数继续降低，阶位不低于 1。
11. Cancel 只允许在折叠中执行，返回按已折叠次数折算的坯料并进入已取消状态；取消不恢复已经损耗的碳含量。
12. 快照保留坯料标识、层数、碳含量、折叠次数、状态、成型帧与阶位；Restore 拒绝空载荷或无法识别的载荷，返回 ErrBadSnapshot 且状态不变。

硬约束：一次折叠必须把层数、碳含量与折叠次数作为一次写入，任一预算不满足则整次折叠不生效（原子性）；折叠逐次进行，淬火只能在成型后结算且只结算一次（顺序与幂等）；折叠次数、层数上限与淬火窗口帧数都受预算限制（上限）；同一坯料在相同起始参数与相同折叠次数下必须得到相同的层数、碳含量与阶位（确定性）。

请交回连续折叠的层数与碳含量逐次记录、超窗淬火与窗口内淬火同参数下的阶位差，以及取消后剩余的折叠次数折算结果。

## 运行方式

```bash
go test ./...
```
