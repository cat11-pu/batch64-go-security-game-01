# batch64-go-game-render-05

模块路径：`gsb/batch64-go-game-render-05`
包名：`task`
实现文件：`penumbra_sample_scheduler.go`
用例目录：`tests/`

## 题面

阴影边缘在遮挡体贴近接收面时仍然过软，接收面远离遮挡体时边缘宽度又几乎不变；同一像素在不同帧里采样方向固定，带状伪影明显；半影宽度变大后采样数没有跟着上移，远处接收面直接沿用最低档。范围是 gsb/batch64-go-game-render-05 的 penumbra_sample_scheduler.go，包名 task，核心类型 PenumbraSampleScheduler，负责遮挡体搜索、平均深度、半影宽度、采样数区间、核旋转与预算封存。

公开接口：NewPenumbraSampleScheduler(cfg PenumbraConfig) *PenumbraSampleScheduler；Config() PenumbraConfig；SetShadowMap(width, height int, depth []float64) error；Generation() int；AddReceiver(x, y int, depth float64) (int, error)；Receiver(id int) (Receiver, bool)；ProcessReceiver(id int) (PenumbraResult, error)；ProcessFrame() ([]PenumbraResult, error)；Result(id int) (PenumbraResult, bool)；RotationFor(x, y int) float64；BeginFrame()；Stats() PenumbraStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. SetShadowMap 要求宽高为正、深度数组长度等于宽乘高、每个深度都在零到一之间且大于零，否则返回 ErrInvalidShadowMap 且旧贴图不变；成功后代次加一。
2. 接收面坐标必须落在贴图范围内，深度必须大于零且不超过一；越界返回 ErrOutOfBounds，非法深度返回 ErrInvalidInput；编号从零开始分配。
3. 搜索半径内按切比雪夫距离取样本，不含接收面自身像素；深度严格小于接收面深度的样本计为遮挡体，记录遮挡体数量与平均深度。
4. 接收面深度与遮挡体平均深度之差乘以光源尺寸再除以平均深度得到半影宽度；搜索半径内没有遮挡体时半影宽度为零、结果全亮且不消耗采样预算。
5. 接收面深度与遮挡体平均深度相等时半影宽度为零，按硬边比较处理，不产生负宽度。
6. 采样数从最小采样数起算，半影宽度每增加一个 BandWidth 上移一个区间，最终夹在最小采样数与最大采样数之间。
7. 每像素采样数还受 MaxSamplesPerPixel 硬上限约束；计算出的采样数超过该上限时直接取该上限，不改变已经提交的其他接收面结果。
8. 采样核按像素坐标派生的旋转角旋转，旋转角落在零到整圈之间；旋转只改变样本方向，不改变采样半径与采样数区间。
9. 逐样本比较阴影贴图深度：样本处深度不小于接收面深度记为受光，否则记为遮挡；受光样本数除以采样数得到受光比例。
10. 单帧从帧游标起最多处理 MaxReceiversPerFrame 个接收面；超预算接收面保持上一次结果且 Updated 为 false，帧游标停在下一次该处理的接收面。
11. BeginFrame 把帧游标与帧内处理数归零，不改变贴图、接收面与上一次结果；ProcessReceiver 按编号单独处理，不推进帧游标。
12. 快照包含配置、贴图、代次、接收面、上一次结果与帧游标；恢复后 ProcessFrame 从游标处继续。Restore 空载荷或损坏载荷返回 ErrBadSnapshot 且当前状态不变。

硬约束：同一贴图代次、同一接收面与同一光源尺寸必须产生逐像素相同的半影宽度、采样数与受光比例（确定性/顺序）；单帧可搜索的接收面数与每像素采样数各有硬上限，超预算接收面回退到上一个采样区间且不改变已提交像素（上限/预算）；搜索游标、平均深度累计与已处理接收面必须随快照往返，恢复后从下一接收面继续（快照/恢复）；SetShadowMap 必须整表替换，处理过程中不得读到新旧深度混合的半张贴图（原子性）。

请交回贴近与远离两种遮挡距离下的半影宽度与采样数区间、全遮挡与半遮挡两种受光比例、超预算接收面的更新标记，以及一次快照往返后帧游标停靠的位置。

## 运行方式

```bash
go test ./...
```
