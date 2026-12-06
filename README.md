# batch64-go-game-render-08

模块路径：`gsb/batch64-go-game-render-08`
包名：`task`
实现文件：`mip_chain_downsampler.go`
用例目录：`tests/`

## 题面

贴图在缩放时出现了两类问题：同一张黑白棋盘在带 sRGB 标记时逐级缩小后整体偏亮，奇数边长的贴图在右侧与下侧边缘出现偏色，同一张贴图在不同机器上生成的层数也不一致；显存预算耗尽后仍被写入了半张未完成的层，采样读到全黑。需要在模块 `gsb/batch64-go-game-render-08` 的文件 `mip_chain_downsampler.go` 中实现包名 task、核心类型 MipChainDownsampler 的逐级归并：从源层生成下一层，按盒式窗口取样，并在预算内维护每一层的完成状态。

公开接口：NewMipChainDownsampler(cfg MipChainConfig) *MipChainDownsampler；Config() MipChainConfig；SetSource(width, height int, pixels []MipPixel) error；SourceSize() (int, int)；BeginNextLevel() (LayerInfo, error)；GenerateRows(rows int) (int, error)；GenerateLevel() (LayerInfo, error)；LevelCount() int；Layer(level int) (LayerInfo, error)；PixelAt(level, x, y int) (MipPixel, error)；PendingLevel() (LayerInfo, bool)；Stats() MipStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 源层宽高必须为正，像素数量必须与宽高一致；重新设置源层会丢弃已生成的整条链。
2. 每层宽高分别取上一层的一半，宽高减半后出现奇数时向上取整，不向下截断。
3. 源层宽或高为一时下一层仍为一，按自身复制，不提前终止链。
4. 每个目标像素对源层至多四个对应样本做盒式平均；源层宽或高为奇数时边缘样本按复制重复计入，不越界读取。
5. 带 sRGB 标记的纹理先把颜色通道解码到线性空间再平均，写回时重新编码；逐个样本解码、平均后再逐个编码，不能把已编码的均值直接当作线性值；alpha 通道始终按线性平均。
6. 单次生成的层数与总像素数各有硬上限；下一层像素数超过剩余预算时不创建该层，层保持未定义且不占用后续预算。
7. 已生成的层不得回改；层号从源层的零开始递增，重建链必须重新设置源层。
8. 逐行生成从当前行游标继续，一次请求的行数超过剩余行数时只写到层末并返回实际行数；写满后该层标记为完成。
9. 已有一层处于生成中时不允许再开启下一层；开启下一层必须校验剩余层数与像素预算。
10. 未定义的层或未写入的行读取像素必须失败，越界坐标也不得返回零值；已完成层的像素在后续层生成后保持不变。
11. 统计必须给出已生成层数、已写像素数、剩余预算、当前生成层与行游标。
12. 快照必须包含源层、各层像素、层号、行游标与预算消耗；恢复后从下一行继续，不重写已完成层。Restore 拒绝空载荷与无法识别的载荷，现有链保持不变。

硬约束：同一源层与同一 sRGB 标记产生逐层逐像素相同的输出，样本累加顺序不影响结果（确定性/顺序）；层数与总像素数各有硬上限，超预算层不创建也不占用后续预算（上限/预算）；层号、行游标与已写像素随快照往返，恢复后从下一行继续（快照/恢复）。

请交回带 sRGB 标记时黑白样本的平均值、已生成层数与剩余预算，以及中途恢复后补齐的层尺寸。

## 运行方式

```bash
go test ./...
```
