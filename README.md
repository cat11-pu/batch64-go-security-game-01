# batch64-go-game-render-02

模块路径：`gsb/batch64-go-game-render-02`
包名：`task`
实现文件：`orbit_camera_collision_rig.go`
用例目录：`tests/`

## 题面

第三人称轨道相机在贴墙移动时穿进墙体，离开墙体后又瞬间弹回，画面在两种臂长之间来回跳；把俯仰推到上限后，反向输入的第一帧没有反应，视角卡住；遮挡消失后的伸长步长也不受控制，一帧就回到最远距离。范围是 gsb/batch64-go-game-render-02 的 orbit_camera_collision_rig.go，包名 task，核心类型 OrbitCameraCollisionRig，负责角度累积与钳制、臂方向遮挡采样、实际臂长回缩、无遮挡后的逐帧伸长以及状态快照。

公开接口：NewOrbitCameraCollisionRig(cfg CameraConfig, target Vec3) *OrbitCameraCollisionRig；Config() CameraConfig；SetTarget(target Vec3) error；SetObstructionProfile(samples []ArmSample) error；ApplyInput(in OrbitInput) error；Tick() (CameraState, error)；State() CameraState；ArmDirection() Vec3；EyePosition() Vec3；Stats() CameraStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset() error。

需要落地的行为：
1. 构造后偏航为零、俯仰为零、帧号为零，期望臂长与实际臂长都取 StartDistance，并夹在最小与最大臂长之间。
2. ApplyInput 只累加偏航、俯仰与期望臂长的输入，偏航允许在任意实数范围累积；任一分量非有限值返回 ErrInvalidInput，且不改变任何状态。
3. 期望臂长在 ApplyInput 内立即夹到最小与最大臂长之间；实际臂长不得大于期望臂长，期望臂长变小时当帧生效。
4. Tick 先把偏航按整圈回绕到零到三百六十度之间，再把俯仰夹到上下限；俯仰恰等于上限时正的增量不再累加，负的增量立即生效，不出现反向卡死。
5. 沿臂方向按 SampleSpacing 取等距采样点，最多 MaxSamples 个；取第一个其命中距离不大于该采样点沿臂距离的命中，把实际臂长压到命中距离减 MinClearance。
6. 命中距离小于最小间隙时，回缩距离取下限 MinClearance 与 MinDistance 中较大者，相机不得穿到目标背后，也不得出现负臂长。
7. 回缩当帧生效；有命中期间实际臂长只减不增，期望臂长不被回缩或伸长改写。
8. 无命中的连续帧数逐帧增加；连续无命中达到 ClearFrames 之后，实际臂长每帧按 ExtendStep 向期望臂长伸长，到达期望臂长即停，不越过。
9. 采样预算 MaxSamples 不足以覆盖期望臂长时，剩余段按无遮挡处理，但该帧不伸长，只保持当前实际臂长。
10. 偏航、俯仰、期望臂长、实际臂长、连续无命中计数与帧号进入快照；恢复后从下一帧继续，不重放输入，也不重新采样已经过去的帧。
11. Restore 空载荷或损坏载荷返回 ErrBadSnapshot 且当前状态不变；Reset 回到构造后的初始状态并清空统计，保留遮挡采样表。
12. ArmDirection 返回由偏航与俯仰决定的单位方向；EyePosition 等于目标位置加上该方向乘以实际臂长；SetTarget 对非有限坐标返回 ErrInvalidInput。

硬约束：同一目标、同一输入序列与同一遮挡采样表必须产生逐帧相同的角度与实际臂长（确定性/帧序）；实际臂长在任何一帧都夹在最小臂长与期望臂长之间，采样预算耗尽后只允许保持不允许伸长（上限/预算）；偏航、俯仰、实际臂长与连续无命中计数必须随快照往返，恢复后下一帧与未中断时逐字段一致（快照/恢复）；SetObstructionProfile 必须整体替换采样表，采样过程中不得读到半张新表（原子性）。

请交回遮挡前后的实际臂长与期望臂长对比、采样预算不足时的帧数与伸长计数、俯仰限位下的角度结果，以及一次快照往返后下一帧的完整状态。

## 运行方式

```bash
go test ./...
```
