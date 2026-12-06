# batch64-go-safety-auth-19

模块路径：`gsb/batch64-go-safety-auth-19`
包名：`task`
实现文件：`attribute_certificate_gate.go`
测试目录：`tests/`

## 题面

属性证书的裁决出现偏差：只带持有者标识、没有对应密钥的证明也能换到属性；证书仍在有效时段内，但签发者已被撤销时仍被放行；同名属性在证书里有多个值时被重新排序。范围是 gsb/batch64-go-safety-auth-19 的 attribute_certificate_gate.go，包名 task，核心类型 AttributeCertificateGate，负责证书登记、持有者证明核对、签发者信任裁决、有效时段与撤销状态检查。

公开接口：NewAttributeCertificateGate(cfg GateConfig) *AttributeCertificateGate；Config() GateConfig；SetNow(now time.Time)；RegisterCertificate(cert Certificate) error；RevokeCertificate(serial string) error；RevokeIssuer(issuer string) error；Admit(serial string, proof HolderProof) (GateDecision, error)；Lookup(serial string) (Certificate, bool)；Stats() GateStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 登记证书时证书编号、持有者标识、持有者密钥、签发者都不能为空，属性至少一条且名称与值都不能为空，有效期结束必须晚于开始且晚于当前时刻，否则返回 ErrInvalidRequest。
2. 证书编号重复返回 ErrCertificateExists；登记数量不得超过 MaxCertificates，超出返回 ErrCertificateBudget 且不写入；非正值表示不设上限。
3. Admit 先从已登记证书取件；证书编号不存在返回 ErrCertificateNotFound；每次裁决都重新核对，不沿用上一次结论。
4. 持有者证明的持有者标识、持有者密钥、随机数与证明值缺一不可，缺失返回 ErrProofMissing，且不释放任何属性，也不改变撤销状态。
5. 证明中的持有者标识与持有者密钥都必须与证书绑定一致，任一不同返回 ErrHolderMismatch；只比对持有者标识不算通过。
6. 证明必须通过构造时传入的校验函数；函数为空或返回假返回 ErrProofRejected，不释放任何属性。
7. 签发者必须在登记信任集合内，否则返回 ErrIssuerUntrusted；签发者被撤销时，即使证书仍在有效时段内也返回 ErrIssuerRevoked。
8. 当前时刻早于有效期开始返回 ErrNotYetValid；到达有效期结束时刻返回 ErrExpired，开始时刻本身视为有效。
9. 已撤销证书返回 ErrRevoked；撤销未知证书编号返回 ErrCertificateNotFound，重复撤销同一编号视为成功且只计一次。
10. 裁决通过时按证书声明的顺序返回全部属性，不得去重、补全或重排；同名属性的多个值按声明顺序保留。
11. RevokeIssuer 对空签发者返回 ErrInvalidRequest，重复撤销同一签发者视为成功；Stats 返回证书数、通过次数、拒绝次数、已撤销证书数与已撤销签发者数。
12. 快照必须保留证书、属性顺序、有效时段、证书撤销状态、签发者撤销状态与计数；恢复后同一证明的裁决与快照前一致，已撤销证书与已撤销签发者不得复活；Restore 拒绝空载荷与无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。

硬约束：裁决与撤销必须原子完成，撤销生效后不得再放行同一证书（并发/原子）；缺少证明、验签失败、签发者不受信或已撤销时一律拒绝，不得降级放行（失败关闭）；重复撤销幂等，属性顺序只由证书声明决定（幂等/顺序）；登记数量有上限，超出必须失败关闭（上限/预算）。

请交回一次通过裁决的属性顺序、缺证明与不受信签发者两类拒绝的计数，以及撤销证书后同一证明的裁决结果。

## 运行方式

```bash
go test ./...
```
