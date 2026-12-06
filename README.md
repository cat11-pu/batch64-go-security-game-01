# batch64-go-safety-auth-09

模块路径：gsb/batch64-go-safety-auth-09
包名：task
实现文件：eap_identity_privacy.go
用例目录：tests/

## 题面

隧道认证在内层身份揭示时出现了三类问题：外层身份直接带着真实用户标识，仍被当作路由信息接受；隧道尚未建立就请求内层身份，模块提前处理并把它记进了会话；内层身份属于另一个认证域时，会话仍继续并回退使用外层身份。结果是一次会话无法证明内外身份属于同一认证域，审计记录也无法还原揭示顺序，也无法区分匿名路由与真实用户。

需要在模块 gsb/batch64-go-safety-auth-09 的文件 eap_identity_privacy.go 中实现包名 task、核心类型 EapIdentityPrivacy 的内外身份分离。它保存内外身份映射（外层身份、认证域、内层身份、隧道状态），负责解析外层身份、按域打开隧道、建立隧道、揭示内层身份并核对域一致性。

公开接口：NewEapIdentityPrivacy(cfg RealmConfig) *EapIdentityPrivacy；Config() RealmConfig；SetNow(now time.Time)；ParseOuterIdentity(value string) (OuterIdentity, error)；OpenTunnel(outer string) (Session, error)；EstablishTunnel(sessionID string) error；RevealInner(sessionID, inner string) (Session, error)；Terminate(sessionID, reason string) error；Session(sessionID string) (Session, bool)；ActiveTunnels() []Session；Stats() PrivacyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 外层身份只允许两种形态：带至少一个点的纯认证域，或 anonymous 字面量；含 @、含空白或不是 anonymous 又缺少点的裸标识返回 ErrOuterLeaksIdentity；空值或含协议、路径返回 ErrInvalidRequest。
2. 纯域名外层先归一（小写、去末尾点、全角折半角），必须命中登记域；未登记返回 ErrUnknownDomain。
3. 匿名外层路由到默认域；默认域必须在登记域内，否则打开失败返回 ErrUnknownDomain。
4. OpenTunnel 分配会话标识并记录外层、域、状态 opened 与打开时刻；活动隧道数达到 MaxTunnels 返回 ErrTunnelBudget，不分配标识。
5. 外层长度超过 MaxIdentityLen 返回 ErrIdentityTooLong，不打开会话；非正上限表示不限制。
6. EstablishTunnel 只接受 opened 状态；已建立或已终止返回 ErrInvalidTransition；RevealInner 只接受 established 状态，已认证或已终止同样返回 ErrInvalidTransition；未知会话返回 ErrSessionNotFound。
7. 隧道建立前调用 RevealInner 返回 ErrTunnelNotReady，不得读取、保存或校验传入的内层身份。
8. 内层身份必须是 user@domain，user 与 domain 都非空、无空白、不含第二个 @；不满足返回 ErrInvalidRequest 并终止会话，终止原因记为 invalid_inner。
9. 内层 domain 与外层选定的域逐字相等才进入 authenticated；不等返回 ErrDomainMismatch 并终止会话，终止原因记为 domain_mismatch，内层身份不得写入会话。
10. 内层身份为空或缺失时终止会话，不得回退使用外层身份。
11. 同一外层身份并发建立多条隧道时，每条会话独立核对，终止一条不得影响其他。
12. Terminate 把会话置为 terminated 并释放预算；重复终止返回 ErrSessionTerminated，未知会话返回 ErrSessionNotFound；Session 与 ActiveTunnels 返回副本，调用方修改不得影响内部状态；快照保留全部会话（含终止原因）与计数，Stats 返回打开、建立、认证、终止与拒绝计数，恢复后 RevealInner 与 Stats 与恢复前一致；无法识别的载荷返回 ErrBadState 且状态不变。

硬约束：外层身份不得携带内层用户标识，只用于选择认证域（失败关闭）；隧道建立前不得请求或处理内层身份（顺序/确定性）；活动隧道数受上限约束，达到上限必须拒绝而不是淘汰已有会话（上限/预算）；会话状态、终止原因与计数必须随快照往返（快照/恢复）；同一外层的并发隧道必须各自独立核对（并发/原子）。

请交回外层带真实用户标识与内层跨域各自的终止结果、隧道建立前揭示内层身份的会话状态，以及快照恢复后继续揭示内层的结论。

## 运行方式

```bash
go test ./...
```
