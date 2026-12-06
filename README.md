# batch64-go-safety-auth-16

模块路径：`gsb/batch64-go-safety-auth-16`
包名：`task`
实现文件：`openpgp_trust_graph.go`
测试目录：`tests/`

## 题面

公钥目录的信任判定出现偏差：一个只被普通密钥签过名的密钥被当成有效，另一个由登记信任锚签发且尚未过期的密钥却被判为无效；撤销一条签名后，沿该签名获得信任的下游密钥仍留在有效名单里。范围是 gsb/batch64-go-safety-auth-16 的 openpgp_trust_graph.go，包名 task，核心类型 OpenpgpTrustGraph，负责密钥登记、信任锚维护、签名边增删与信任判定。

公开接口：NewOpenpgpTrustGraph(cfg TrustConfig) *OpenpgpTrustGraph；Config() TrustConfig；SetNow(now time.Time)；AddKey(keyID string, expiresAt time.Time) error；AddTrustAnchor(keyID string) error；RemoveTrustAnchor(keyID string) error；AddSignature(signerKeyID, targetKeyID string) error；RevokeSignature(signerKeyID, targetKeyID string) error；SignaturesOf(keyID string) []SignatureEdge；Evaluate(keyID string) (TrustResult, error)；ValidKeys() []string；Stats() TrustGraphStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 密钥标识不能为空，到期时刻必须严格晚于当前时刻；重复登记同一标识返回 ErrKeyExists，未登记密钥返回 ErrKeyNotFound。
2. 只有登记过的信任锚能作为信任起点；重复登记同一信任锚视为成功，移除未登记密钥或非信任锚返回 ErrAnchorNotFound。
3. 签名边只能建立在两个已登记密钥之间，方向由签名者指向被签名者；标识为空返回 ErrInvalidRequest，任一端缺失返回 ErrKeyNotFound。
4. 同一对签名者与被签名者只保留一条活动签名边，重复写入视为成功，签名计数不增加。
5. 信任只沿签名方向从信任锚向外传播；无法从任何信任锚到达的密钥判定为无效，路径为空。
6. 传播深度按边数计算，信任锚自身深度为零；深度超过 MaxDepth 的密钥不参与判定；MaxDepth 非正时只有未过期的信任锚有效。
7. 每个签名者最多保留 MaxSignaturesPerNode 条活动签名边，超出返回 ErrSignatureBudget 且不写入；非正值表示不设上限。
8. RevokeSignature 立即把签名边从传播图中移除；再次撤销同一条边返回 ErrSignatureRevoked，撤销从未登记的边返回 ErrSignatureNotFound。
9. 密钥到达到期时刻即不再有效，不能作为信任目标；密钥过期后它发出的签名边也随之失效，过期的信任锚同样不能启动传播。
10. Evaluate 返回最短深度路径；同一深度存在多条路径时，按路径上密钥标识的字典序选取，使不同登记顺序得到相同结果；图中出现环时每条路径只展开一次，不得无限展开。
11. ValidKeys 返回全部有效密钥标识的升序列表；Stats 返回密钥数、信任锚数、活动签名数、已撤销签名数与有效密钥数。
12. 快照必须保留密钥、到期时刻、信任锚、活动签名和已撤销签名；恢复后的判定与快照前一致；Restore 拒绝空载荷和无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。

硬约束：并发判定与撤销必须原子完成，判定过程中不得看到半条签名边（并发/原子）；同一由信任锚出发的判定，不论并发顺序与登记顺序都必须返回相同路径（确定性/顺序）；深度与每个签名者的签名条数都有上限，超出必须失败关闭（上限/预算）；快照往返必须保留撤销状态与到期时刻，恢复后不得让已撤销的边重新参与传播（快照/恢复）。

请交回信任锚到目标密钥的最短路径与深度、一次撤销前后的有效密钥差异，以及快照往返前后的判定与计数。

## 运行方式

```bash
go test ./...
```
