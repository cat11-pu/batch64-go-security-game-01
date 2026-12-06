# batch64-go-safety-auth-17

模块路径：`gsb/batch64-go-safety-auth-17`
包名：`task`
实现文件：`x3dh_prekey_bundle.go`
测试目录：`tests/`

## 题面

身份认证流程中的预密钥包领取出现异常：两个领取方拿到了同一枚一次性预密钥，重放同一消耗请求仍然返回完整包，耗尽之后旧编号又被重新发出。范围是 gsb/batch64-go-safety-auth-17 的 x3dh_prekey_bundle.go，包名 task，核心类型 X3dhPrekeyBundle，负责身份密钥发布、签名预密钥验签、一次性预密钥的原子消耗与剩余数量统计。

公开接口：NewX3dhPrekeyBundle(cfg PrekeyConfig) *X3dhPrekeyBundle；Config() PrekeyConfig；SetNow(now time.Time)；Publish(identityKey, signedPreKey, signature string, oneTime []string) error；Refill(identityKey string, oneTime []string) error；RotateSignedPrekey(identityKey, signedPreKey, signature string) error；Claim(identityKey string) (PrekeyBundle, error)；Consume(identityKey string, oneTimeID int) error；Remaining(identityKey string) int；IsConsumed(identityKey string, oneTimeID int) bool；Stats() PrekeyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 发布时身份密钥、签名预密钥和签名都不能为空，每组一次性预密钥的每个值也不能为空，否则返回 ErrInvalidRequest；同一身份密钥重复发布返回 ErrBundleExists。
2. 一次性预密钥按发布顺序从 1 开始编号；可用数量不得超过 MaxOneTime，超出返回 ErrPrekeyBudget 且整次发布不写入；非正值表示不设上限。
3. 验签由构造时传入的校验函数完成；函数为空或返回假时，Claim 与 Consume 都返回 ErrBadSignature，且不消耗任何一次性预密钥。
4. Claim 成功时原子消耗编号最小的一枚可用预密钥，返回包中的编号、密钥值、剩余数量与发布时间必须与登记一致。
5. 没有可用一次性预密钥时，Claim 返回不含一次性密钥的包，一次性编号为零、密钥值为空、剩余数量为零，签名预密钥仍然返回。
6. Consume 按编号显式消耗；编号为零、负数或超过已发布范围返回 ErrPrekeyNotFound，已消耗的编号再次消耗返回 ErrPrekeyConsumed。
7. Refill 追加一次性预密钥，新编号接在历史最大编号之后；追加后可用总数仍受 MaxOneTime 约束，空值返回 ErrInvalidRequest，未知身份密钥返回 ErrBundleNotFound。
8. RotateSignedPrekey 只替换签名预密钥与签名；身份密钥为空、预密钥为空或签名为空返回 ErrInvalidRequest，未知身份密钥返回 ErrBundleNotFound，已有消耗记录与剩余数量不变，轮换后旧签名不得再用于领取。
9. 任何一次成功消耗都必须留下编号记录，Remaining 与 IsConsumed 必须与消耗记录一致；未知身份密钥的 Remaining 为零，IsConsumed 为假。
10. Stats 返回已发布包数、成功领取次数、已消耗总数、验签失败次数与耗尽领取次数。
11. 快照必须保留身份密钥、签名预密钥与签名、全部一次性预密钥及消耗记录；恢复后剩余数量、已消耗编号与耗尽状态必须与快照前一致；Restore 拒绝空载荷与无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。
12. 编号回绕后不得与任何尚未消耗的编号冲突；同一领取方并发取包时，每次成功领取必须得到不同编号，不能重复发出同一枚密钥。

硬约束：一次性预密钥的消耗必须原子完成，同一编号只允许成功一次（并发/原子）；已消耗编号、耗尽状态与剩余数量必须随快照往返，恢复后不得复活旧编号（快照/恢复）；同一领取请求被重复提交时只能生效一次（幂等/顺序）；每组可用一次性预密钥数量有上限，超出必须整次失败关闭（上限/预算）。

请交回连续三次领取得到的编号序列、一次重复消耗前后的剩余数量，以及快照恢复后耗尽状态与原状态的对照。

## 运行方式

```bash
go test ./...
```
