# batch64-go-safety-sys-08

模块路径：`gsb/batch64-go-safety-sys-08`
包名：`task`
实现文件：`epoll_interest_generation.go`
用例目录：`tests/`

## 题面

文件描述符号被关闭并重新编号后，旧的监视令牌仍能命中新打开的文件；复制描述符后关闭原号，监视项被提前移除；监视实例嵌套后，最后一个引用的关闭顺序不同，事件投递结果也不一样。描述符号只是查找提示，不能当作隔离边界，真正决定监视存活的是打开文件描述身份和注册令牌。需要在模块 `gsb/batch64-go-safety-sys-08` 的文件 `epoll_interest_generation.go` 中实现包名 `task`、核心类型 `EpollInterestGeneration` 的描述符代际监视：描述打开与复制、关闭与引用计数、监视注册、令牌查找、事件投递与嵌套深度。

公开接口：NewEpollInterestGeneration(cfg InterestConfig) *EpollInterestGeneration；Config() InterestConfig；Open(path string) (int, error)；Dup(fd int) (int, error)；Close(fd int) error；Register(fd int, mask uint32) (Watch, error)；Modify(token string, mask uint32) error；Remove(token string) error；Lookup(token string) (Watch, bool)；Deliver(fd int, events uint32) (Delivery, error)；DescriptorStatus(fd int) (DescriptorStatus, bool)；Nest(parentToken string, child *EpollInterestGeneration) error；Depth() int；Stats() InterestStats。

需要落地的行为：
1. 打开路径必须非空；打开选取当前最小可用的描述符号，并生成单调递增、永不复用的描述身份；MaxWatches 为正时监视项数封顶。
2. Dup 要求描述符号存在，复制共享同一描述身份并增加引用计数；未知描述符号返回 ErrDescriptorNotFound。
3. Close 只解除该描述符号的绑定；仍有其他描述符引用同一描述时监视保持活动；最后一个引用关闭时，同一步移除监视项、使令牌失效并释放描述符号。
4. 注册要求描述符号存在且事件掩码非零；同一描述身份在一个实例内只能有一个活动监视，重复注册返回 ErrAlreadyWatched；超过监视预算返回 ErrWatchBudget。
5. 令牌文本长度不得超过 MaxTokenBytes；超出返回 ErrTokenTooWide 且不创建监视；令牌由描述身份与注册序号决定，显式移除后重新注册必须得到不同令牌。
6. Modify 只接受活动令牌与非零掩码；未知或已失效令牌返回 ErrWatchNotFound。
7. Remove 显式移除活动监视并使其令牌失效，描述符仍可继续使用；对已失效令牌再次移除返回 ErrWatchNotFound。
8. Lookup 只返回活动监视；因最后引用关闭或显式移除而失效的令牌一律返回 false。
9. Deliver 要求描述符号存在且事件掩码非零；目标描述没有活动监视时返回 Delivered 为 false 且不报错；命中监视时累计投递次数并返回该监视的令牌。
10. 描述符号被释放后再次打开必须生成新的描述身份，旧令牌不得命中新描述；同一描述的所有副本投递到同一个监视。
11. Nest 要求父令牌活动、子实例非空且不是自身；嵌套深度超过 MaxDepth 返回 ErrDepthExceeded；Depth 返回本实例深度；Stats 汇总打开描述数、打开描述符号数、活动监视数、失效令牌数与嵌套深度，供审计核对。
12. Config 返回构造配置；MaxWatches 与 MaxDepth 非正表示不限制，MaxTokenBytes 非正使用默认宽度；嵌套失败时父监视与子实例深度都不得改变。

硬约束：引用计数递减、监视移除与令牌失效必须在一步内完成，并发关闭只能看到监视完整或已失效（并发/原子）；描述符号复用必须先赋予新身份再允许注册，旧令牌不得命中新描述（顺序）；监视数、嵌套深度与令牌宽度都封顶，越界必须失败关闭（上限/预算）。

请交回复制描述符后关闭其中一个号时的引用计数与监视状态、最后引用关闭后的失效令牌计数，以及复用描述符号后得到的新身份。

## 运行方式

```bash
go test ./...
```
