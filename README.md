# batch64-go-game-render-03

模块路径：`gsb/batch64-go-game-render-03`
包名：`task`
实现文件：`clearcoat_response_evaluator.go`
用例目录：`tests/`

## 题面

清漆车漆在斜视时发白，基础层高光被清漆层重复叠加，总反射超过入射能量；清漆法线强度为零的材质仍把高光挪到几何法线之外；同一帧里材质条目超过预算后，被跳过的条目沿用旧结果却仍被标成已更新，下游据此把旧高光当成新结果。范围是 gsb/batch64-go-game-render-03 的 clearcoat_response_evaluator.go，包名 task，核心类型 ClearcoatResponseEvaluator，负责材质登记、双层法线混合、菲涅尔权重、能量扣减与逐帧预算。

公开接口：NewClearcoatResponseEvaluator(cfg CoatConfig) *ClearcoatResponseEvaluator；Config() CoatConfig；RegisterMaterial(m CoatMaterial) error；RemoveMaterial(name string) error；Material(name string) (CoatMaterial, bool)；BlendNormal(name string, geometric, coat Vec3) (Vec3, error)；FresnelWeight(name string, cosTheta float64) (float64, error)；Evaluate(sample CoatSample) (CoatResponse, error)；EvaluateFrame(samples []CoatSample) ([]CoatResponse, error)；LastResponse(name string) (CoatResponse, bool)；Stats() CoatStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. 材质名非空且唯一；颜色分量、基础粗糙度、清漆粗糙度、法线强度与 CoatF0 都必须在零到一之间，越界返回 ErrInvalidMaterial；重复登记返回 ErrMaterialExists 且不覆盖旧参数。
2. RemoveMaterial 删除材质与它的上一次结果；未知材质返回 ErrMaterialNotFound；Material 返回登记参数的副本，调用方修改副本不得影响内部参数。
3. BlendNormal 用材质登记的清漆法线强度把几何法线与清漆法线混合并归一化；强度为零返回几何法线，强度为一返回清漆法线；零向量返回 ErrInvalidSample，未知材质返回 ErrMaterialNotFound。
4. 清漆法线强度为零时清漆层仍按几何法线产生反射，只是不再扰动法线；强度只影响清漆层使用的法线，不改变基础层法线。
5. FresnelWeight 在入射余弦为一取 CoatF0，余弦为零或负取一，余弦大于一按一处理；权重随余弦减小单调不减，结果始终在零到一之间。
6. Evaluate 要求视线与两条法线都能归一化，任一为零向量返回 ErrInvalidSample；未知材质返回 ErrMaterialNotFound，被拒绝的样本不计入求值次数，也不改写上一次结果。
7. 基础层高光沿用几何法线，清漆层高光使用混合法线；混合法线只影响清漆层，基础层不得使用它，基础层漫反射始终按材质基色保留。
8. 先算清漆菲涅尔权重，清漆反射按该权重取用；基础层反射按一减该权重扣减，两层反射相加等于入射能量，任何材质都不得超过入射能量。
9. 菲涅尔权重达到一时基础层反射为零，但基础层漫反射仍按材质基色保留，不得把漫反射一并扣成零。
10. 清漆层有效粗糙度取材质粗糙度与 MinCoatRoughness 的较大者，只有清漆层高光宽度受该下限约束，基础层宽度仍取基础粗糙度；清漆层粗糙度低于下限时不得改动基础层。
11. 单帧求值条目数受 MaxMaterialsPerFrame 限制；超预算条目保持该材质上一次结果并把 Updated 置为 false，不消耗后续预算，也不清除已求值结果。
12. 快照包含材质参数、法线混合权重、逐材质上一次结果、帧号与预算游标；恢复后从下一条目继续。Restore 空载荷或损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一组材质参数、同一法线与同一视线必须产生逐样本相同的两层权重与合成颜色（确定性/顺序）；单帧材质条目数有硬上限，超预算条目失败关闭为未更新状态，不挤占已求值条目（上限/预算）；材质参数、法线混合权重与上一次结果必须随快照往返，恢复后的下一次求值与未中断时逐字段一致（快照/恢复）；RegisterMaterial、RemoveMaterial 与 Evaluate 必须互斥执行，并发求值不得看到半更新材质（并发/原子）。

请交回双层反射在垂直与掠射两种视线下的权重与能量、同一材质改变清漆法线强度后的清漆层结果、超预算条目的更新标记，以及一次快照往返后的逐材质结果对比。

## 运行方式

```bash
go test ./...
```
