# batch64-go-safety-net-09

模块路径：`gsb/batch64-go-safety-net-09`
包名：`task`
实现文件：`socks5_method_negotiation.go`
用例目录：`tests/`

## 题面

代理入口在多方法协商时把调用方没有提供的方法也回了回去；调用方只给出用户名口令方式时，服务端仍然按无认证继续；还有连接在用户名口令子协商里长度声明与实际不符后，调用方换一种方法继续使用同一连接，未认证的会话被当成已认证放行。方法列表、选中方法与子协商状态之间没有留下可核对的记录，失败连接也没有关闭，凭证校验结果无法追溯。需要在模块 `gsb/batch64-go-safety-net-09` 的文件 `socks5_method_negotiation.go` 中实现包名 `task`、核心类型 `Socks5MethodNegotiation` 的方法协商：接收方法列表、选定方法、执行一次用户名口令子协商并记录认证结果。

公开接口：NewSocks5MethodNegotiation(cfg NegotiationConfig) *Socks5MethodNegotiation；Config() NegotiationConfig；Open(connID string) (ConnState, error)；OfferMethods(connID string, methods []byte) (Selection, error)；SubNegotiate(connID string, payload []byte) error；Close(connID string) error；State(connID string) (ConnState, bool)；AuthResult(connID string) (AuthResult, bool)；Stats() NegotiationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 连接标识必须非空，重复打开返回 ErrConnectionExists；同时未关闭的连接数量受 MaxConnections 限制，超限返回 ErrConnectionBudget 且不建立记录；关闭一个连接后名额立刻释放。
2. 未知连接上的操作返回 ErrConnectionUnknown，已关闭连接上的操作返回 ErrConnectionClosed；Close 对同一连接重复调用视为成功，关闭计数不得重复增加。
3. OfferMethods 只能在连接刚打开时调用一次，重复调用返回 ErrInvalidState，不能改选已经记录的方法。
4. 只能从调用方提供且服务端支持的方法中选择，按调用方给出的顺序取第一个双方都支持的方法，不得选择调用方未提供的方法，也不得按服务端偏好重排。
5. 方法列表为空时必须拒绝并关闭连接，不能按默认方法处理，也不能留下待协商状态。
6. 调用方重复提供同一方法时只计一次，不得因为重复项改变选择顺序或选择结果。
7. 无共同方法时返回 ErrNoAcceptableMethod 并关闭连接，不能回退到无认证，失败计数加一，认证结果记为失败。
8. 选中无认证方法 0x00 时直接认证成功并记录认证结果；选中用户名口令方法 0x02 时进入待子协商状态，只有该状态允许执行子协商。
9. 子协商每条连接只允许一次，重复调用返回 ErrSubNegotiationUsed；在非 0x02 方法上调用返回 ErrMethodNotSelected。
10. 子协商载荷首字节版本必须为 0x01，用户名长度与口令长度都必须大于零且与声明完全一致；版本不符或长度不符返回 ErrMalformedCredentials 并关闭连接。
11. 用户名与口令必须匹配配置中的凭证；不符返回 ErrAuthFailed 并记录失败；子协商一旦失败，该连接不得再尝试其他方法，必须关闭。
12. 成功认证后 AuthResult 返回用户名与成功标志；快照保留连接状态、选中方法、子协商次数与全部计数，恢复后待子协商连接仍可继续；空载荷或无法识别的快照返回 ErrBadSnapshot 且现有状态不变。

硬约束：同一条连接上的并发方法列表提交只能产生一个选中结果，其余必须失败且不得改写状态（并发/原子）；连接数量受上限约束，超限必须失败关闭且不留半条记录（上限/预算）；子协商只允许一次，关闭重复调用只计一次，重复方法只计一次（幂等/顺序）；连接状态、选中方法、认证结果与计数必须随快照往返，恢复后已认证连接不得退回待协商（快照/恢复）。

请交回无共同方法时的关闭结论、选中方法后的子协商状态，以及并发提交方法列表时只选中一次的计数。

## 运行方式

```bash
go test ./...
```
