# batch64-go-safety-sys-10

模块路径：`gsb/batch64-go-safety-sys-10`
包名：`task`
实现文件：`loop_autoclear_warden.go`
用例目录：`tests/`

## 题面

两个循环设备先后绑定同一个后备文件，第二次绑定没有失败；带自动清除标记的设备在最后一个打开者关闭后仍占着设备号；后备文件被替换后读写继续成功。这些现象破坏了设备隔离与文件归属。需要在模块 `gsb/batch64-go-safety-sys-10` 的文件 `loop_autoclear_warden.go` 中实现包名 `task`、核心类型 `LoopAutoclearWarden` 的循环设备绑定：设备登记、后备文件身份、独占绑定、打开者计数、末次关闭清除与快照恢复。

公开接口：NewLoopAutoclearWarden(cfg LoopConfig) *LoopAutoclearWarden；Config() LoopConfig；CreateDevice(deviceID string) error；RegisterBacking(path string, sizeBytes int64) (BackingFile, error)；ResizeBacking(path string, sizeBytes int64) error；ReplaceBacking(path string) (BackingFile, error)；Bind(deviceID, path string, autoclear bool) (BindResult, error)；Open(deviceID string) error；OpenForScan(deviceID string) error；Close(deviceID string) error；Read(deviceID string, sectors int64) (IOResult, error)；Write(deviceID string, sectors int64) (IOResult, error)；Unbind(deviceID string) error；DeviceStatus(deviceID string) (DeviceStatus, bool)；Stats() LoopStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 设备标识必须非空且不得重复；MaxDevices 为正时设备数封顶，超出返回 ErrDeviceLimit；设备登记后默认为空闲。
2. 后备文件路径必须非空，大小至少 512 字节；超过 MaxBackingSize 返回 ErrBackingTooLarge；同一路径重复登记返回 ErrBackingExists；每次登记生成单调递增、不复用的身份。
3. ResizeBacking 要求路径已登记且新大小为正，并受 MaxBackingSize 约束；ReplaceBacking 为同一路径生成新的文件身份，已绑定设备随后读写必须失败。
4. Bind 要求设备存在且空闲、后备文件已登记且未被其他设备占用，扇区数按大小除以 512 计，超过 MaxSectors 返回 ErrSectorBudget；同一后备文件被第二个设备绑定返回 ErrBackingInUse，首个绑定保持不变并累计一次拒绝。
5. 绑定登记、独占锁与文件身份记录必须在一步内完成；普通打开与分区扫描打开都计入同一个打开者计数，未绑定设备返回 ErrDeviceUnbound。
6. Close 要求当前打开者计数为正，否则返回 ErrDeviceNotOpen；计数减到零时，带自动清除标记的设备在同一步解除绑定并标记已清除，不带标记的保持绑定。
7. Unbind 只允许在没有打开者时执行，仍有打开者返回 ErrDeviceBusy；未绑定设备返回 ErrDeviceUnbound；解除后设备可重新绑定其他后备文件。
8. Read 与 Write 要求设备已绑定且至少有一个打开者；扇区数必须为正且不超过绑定时的扇区数，否则返回 ErrInvalidRequest；成功时按每扇区 512 字节返回。
9. 读写前必须同时核对后备文件身份与登记大小；任一不符返回 ErrIdentityMismatch，绑定与设备号保持不变，并累计一次身份不符；截断后的失败归责同样走这条路径。
10. DeviceStatus 返回设备标识、绑定标记、后备路径、文件身份、登记大小、扇区数、打开者数、自动清除标记与已清除标记；Stats 汇总设备数、已绑定数、已打开设备数、已清除数、拒绝绑定数与身份不符数，供审计核对。
11. 快照必须保留设备、绑定记录、文件身份、大小、自动清除标记与已清除标记；恢复后绑定关系可继续使用，但活动打开者不随快照恢复，恢复后的打开者计数从零开始；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。
12. Config 返回构造配置；MaxDevices、MaxSectors 与 MaxBackingSize 非正表示不限制；清除与解除绑定失败时不得留下半绑定设备。

硬约束：绑定登记、独占锁与身份记录必须在一步内完成，并发绑定同一后备文件只能有一个设备成功（并发/原子）；自动清除只能在最后一个打开者关闭后触发，解除绑定与清除必须同一步完成（顺序）；设备数、扇区数与后备文件大小都封顶，越界必须失败关闭（上限/预算）；快照往返保留绑定身份与清除标记，恢复后已占用文件不得被第二个设备绑定（快照/恢复）。

请交回第二个设备抢占同一后备文件的拒绝结果、末次关闭后的设备状态与清除计数，以及后备文件身份替换后的读写结论。

## 运行方式

```bash
go test ./...
```
