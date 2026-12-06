# batch64-go-game-av-06

模块路径：`gsb/batch64-go-game-av-06`
包名：`task`
实现文件：`alpha_premultiply_converter.go`
用例目录：`tests/`

## 题面

同一段素材在直通与预乘之间来回流转后，半透明边缘出现整圈偏暗的像素，外侧还冒出一圈黑边；某些帧的颜色整体被压暗了一档，另一些帧切换后只换了一半，两种模式的像素混在同一帧里。排查发现，颜色通道直接截断，alpha 为零的像素被写成黑色，模式标记又在处理过程中被提前改写。需要在模块 `gsb/batch64-go-game-av-06` 的文件 `alpha_premultiply_converter.go` 中实现包名 `task`、核心类型 `AlphaPremultiplyConverter` 的视频帧 alpha 模式换算：按帧登记、按行推进、按预算封存，只有全部行换算完成才翻转模式标记。

公开接口：NewAlphaPremultiplyConverter(cfg AlphaConverterConfig) *AlphaPremultiplyConverter；Config() AlphaConverterConfig；RegisterFrame(frame Frame) error；ConvertFrame(frameID string) (FrameConversion, error)；FrameMode(frameID string) (AlphaMode, bool)；FramePixels(frameID string) ([]Pixel, error)；PendingRows(frameID string) (int, error)；RemainingBudget(frameID string) int；Stats() AlphaConverterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 帧标识必须非空，宽高必须为正，像素数必须等于宽乘高，两种模式只能取直通或预乘，否则返回 ErrInvalidFrame；重复帧标识返回 ErrFrameExists；未知帧返回 ErrFrameNotFound。
2. 每帧登记时获得一份不补充的像素预算；预算按整行扣减，剩余预算不足一整行时该行以及之后的行都保持原值。
3. 直通转预乘时，每个颜色通道按 alpha 与 255 的比例缩放并四舍五入，结果钳到有效位宽；预乘转直通时，颜色通道乘以 255 再除以 alpha 后四舍五入，超过有效位宽钳到最大值。
4. alpha 为零的像素在直通方向不做除法：按上、右、下、左的固定扫描顺序，取第一个在界且 alpha 非零的邻居，直接沿用该邻居在本次换算开始前的颜色通道值；四邻域都不在界或 alpha 都为零时颜色归零，不向更远像素扩散。
5. 换算只写颜色通道，alpha 通道逐位保持，不参与任何取整或缩放。
6. 换算按行从上一游标继续，已换算的行不回改；每行处理前先确认整行预算足够，不会出现只换算半行的情况。
7. 全部行换算完成后，模式标记一次性从源模式翻到目标模式；只要还有未换算的行，标记必须保持源模式，不出现部分行已换算却已翻标记的中间态。
8. 源模式与目标模式相同时整帧不换算，也不消耗像素预算，返回的换算行数和换算像素数都为零。
9. ConvertFrame 返回本次换算行数、跳过行数、换算像素数、剩余预算、预算是否耗尽以及调用后的模式；耗尽后再次调用不得补算，也不得重复计数。
10. PendingRows 返回尚未换算的行数，FramePixels 返回像素副本，调用方修改返回值不影响内部状态，RemainingBudget 返回该帧剩余预算。
11. 快照保留每帧的源模式、目标模式、像素、剩余预算与已换算行数；恢复后从剩余预算和下一行继续，不得补满已耗尽预算；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一帧的并发换算只能完成一次并返回一致结果，预算扣减与模式翻转必须作为整体生效（并发/原子）；模式标记只在全部行完成后翻转，预算不足或中途失败时不得出现部分行已换算却已翻标记的中间态（原子性）；同一帧像素与同一目标模式必须产生逐像素相同的输出，零 alpha 恢复只读换算开始前的副本且扫描顺序固定，不受调用次数影响（确定性）；单帧换算像素数有硬上限，预算不补充，超预算的行保持原值且不占用后续预算（上限/预算）。

请交回半透明边缘的颜色取整结果、零 alpha 像素的邻居取色结论，以及预算不足时的模式标记与剩余行数。

## 运行方式

```bash
go test ./...
```
