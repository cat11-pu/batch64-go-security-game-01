# batch64-go-game-render-10

模块路径：`gsb/batch64-go-game-render-10`
包名：`task`
实现文件：`transparent_layer_partitioner.go`
用例目录：`tests/`

## 题面

半透明混合在瀑布与水花叠加处出现穿插：同一个面在不同帧落到不同层，重叠的两个面偶发同层，三个相互重叠的面又整片消失；一次分层失败后上一组结果也被清空。需要在模块 `gsb/batch64-go-game-render-10` 的文件 `transparent_layer_partitioner.go` 中实现包名 task、核心类型 TransparentLayerPartitioner 的半透明分层：把半透明面投影为屏幕包围矩形，按矩形与深度区间的重叠关系建图，再按重叠程度贪心分层。

公开接口：NewTransparentLayerPartitioner(cfg LayerConfig) *TransparentLayerPartitioner；Config() LayerConfig；AddFace(f TransparentFace) error；RemoveFace(id int) error；Face(id int) (TransparentFace, bool)；FaceCount() int；Overlaps(a, b int) (bool, error)；Build() (LayerLayout, error)；Layout() LayerLayout；LayerOf(faceID int) (int, bool)；Stats() PartitionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 面编号必须为正且唯一；包围矩形必须满足最小坐标小于最大坐标；深度区间必须满足近端小于远端；任一不合法都不得进入面集合。
2. 只有包围矩形严格相交且深度区间真正重叠的两个面之间才建立重叠边；矩形或深度区间只在端点相接时视为不重叠，不建边。
3. 两个面投影相交但深度区间分离时可以进入同一层；深度区间重叠但投影不相交时同样可以同层。
4. 建图后按重叠边数从多到少排列面，边数相同按面编号升序；每次把面放进编号最小的、与已放入面均无边相连且未达到每层面数上限的层。
5. 每层面数有硬上限，达到上限的面进入编号更大的层；总层数也有硬上限，超出时整次分层失败。
6. 遇到奇数长度的重叠环时，把该连通分量内的面合并到其中编号最小的层并记录合并原因；合并后的层不再拆分，即使后续出现空层也不回填。
7. 同层内的两个面允许共享顶点，只要它们之间没有重叠边就不算冲突。
8. 一次分层要么整组提交，要么保留上一次已提交的结果；失败时层表、层内次序与统计都不得部分更新。
9. 层内面的次序按面编号升序；同一面集合与同一投影必须得到相同的层号分配，与登记顺序无关。
10. 层号从零开始，空层保留原编号；未提交过分层时查询层号必须返回不存在。
11. 统计必须给出面数、层数、重叠边数、发生奇环合并的层数与是否已有已提交结果。
12. 快照必须包含面集合、已提交层表与合并原因；恢复后再次分层必须得到与快照前相同的层表。Restore 拒绝空载荷与无法识别的载荷，现有面集合与层表保持不变。

硬约束：同一面集合与同一投影产生相同的分层与层内次序，平局按面编号升序（确定性/顺序）；每层面数与总层数各有硬上限，超限面进入新层而不挤占已满层（上限/预算）；一组分层整体提交或整体回退，不出现部分面已入层而另一部分无层的中间状态（原子性）。

请交回深度区间分离的两个面所在层、每层达到面数上限后的层号，以及奇环合并后的层表与原因。

## 运行方式

```bash
go test ./...
```
