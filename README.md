# batch64-go-game-render-09

模块路径：`gsb/batch64-go-game-render-09`
包名：`task`
实现文件：`particle_force_field_solver.go`
用例目录：`tests/`

## 题面

粒子系统在两张战斗场景里出现同一类偏差：同一片粒子被多个力场同时作用时，不同机器算出的速度不同；远离力场的粒子被莫名吸动；粒子密集的帧里后半段完全不受力，却被统计成已受力。需要在模块 `gsb/batch64-go-game-render-09` 的文件 `particle_force_field_solver.go` 中实现包名 task、核心类型 ParticleForceFieldSolver 的逐帧推进：登记力场与粒子，计算径向与切向加速度，聚合并钳制后更新速度与位置。

公开接口：NewParticleForceFieldSolver(cfg SolverConfig) *ParticleForceFieldSolver；Config() SolverConfig；AddField(f ForceField) error；RemoveField(id int) error；Field(id int) (ForceField, bool)；FieldCount() int；AddParticle(p Particle) error；RemoveParticle(id int) error；Particle(id int) (Particle, bool)；ParticleCount() int；Step(dt float64) (StepResult, error)；Stats() SolverStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

行为与边界：
1. 力场编号必须为正且唯一，作用半径必须为正；粒子编号必须为正且唯一；同一编号重复登记必须失败且不改变既有状态。
2. 粒子到力场中心的距离超出作用半径时该力场不产生力；距离恰好等于作用半径时力为零，但仍算作一次已计算的粒子与力场组合并消耗帧内组合预算。
3. 半径内径向力与切向力都按距离线性衰减到零；径向强度为正时指向力场中心，为负时表示排斥，衰减规则相同且不改变符号。
4. 切向力沿以力场中心为圆心的逆时针切向；粒子恰好位于力场中心时切向方向按固定参考轴确定，不产生零向量。
5. 同一粒子受多个力场影响时按编号升序累加，累加顺序不影响最终加速度；不同登记顺序必须得到逐位相同的结果。
6. 所有力场的加速度合计后先换算为本帧冲量并钳制到逐帧冲量上限，再乘阻尼更新速度，最后按新速度推进位置。
7. 单帧可计算的粒子与力场组合数受硬上限约束；剩余预算不足以覆盖某粒子的全部力场时该粒子不做部分累加，只按阻尼自由漂移并标记为未受力。
8. 预算耗尽后的粒子不消耗后续预算，也不影响已受力粒子的结果；未受力粒子数必须进入本帧结果。
9. 没有受力粒子或没有力场时，所有粒子只按阻尼漂移，位置仍按新速度推进。
10. 帧号每次推进加一；统计必须给出帧号、已计算组合数、已受力粒子数、未受力粒子数与钳制次数。
11. 快照必须包含粒子状态、力场表、帧号与预算统计；恢复后从下一帧继续，粒子位置与速度不得因快照往返变化。
12. Restore 拒绝空载荷与无法识别的载荷，现有粒子与力场保持不变。

硬约束：同一粒子状态与同一力场表产生逐粒子相同的加速度，累加顺序不影响结果（确定性/顺序）；单帧组合数与单粒子冲量各有硬上限，超预算粒子只做阻尼漂移且不消耗后续预算（上限/预算）；粒子状态、力场表与帧游标随快照往返，恢复后从下一帧继续（快照/恢复）。

请交回作用半径外的速度变化、冲量钳制后的速度增量、组合预算耗尽时的未受力粒子数，以及两个反向切向力叠加后的结果。

## 运行方式

```bash
go test ./...
```
