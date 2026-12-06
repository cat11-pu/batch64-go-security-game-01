# batch64-go-safety-auth-14

模块路径：`gsb/batch64-go-safety-auth-14`
包名：`task`
实现文件：`brski_voucher_flow.go`
用例目录：`tests/`

## 题面

设备引导流程中，一台设备拿着另一台设备的引导凭证换到了证书；同一张凭证被重复出示两次后签出了两张证书；凭证到期后仍能换取，注册方标识甚至来自设备自己的声明。需要在 gsb/batch64-go-safety-auth-14 的 brski_voucher_flow.go 中实现包名 task、核心类型 BrskiVoucherFlow，负责登记引导请求、注册方签发凭证、凭证出示与换取证书、凭证撤销与状态查询。

公开接口：NewBrskiVoucherFlow(cfg VoucherConfig) *BrskiVoucherFlow；Config() VoucherConfig；SetNow(now time.Time)；RegisterRegistrar(registrarID, signingKey string) error；RequestBootstrap(deviceID string) (BootstrapRequest, error)；IssueVoucher(requestID, registrarID string) (Voucher, error)；PresentVoucher(voucherID string) (Voucher, error)；RedeemVoucher(voucherID, deviceID, nonce string) (DeviceCertificate, error)；VerifyVoucher(v Voucher) error；RevokeVoucher(voucherID string) error；VoucherState(voucherID string) (Voucher, bool)；Certificate(deviceID string) (DeviceCertificate, bool)；Stats() VoucherStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. RegisterRegistrar 要求注册方标识与签名材料非空，重复登记返回 ErrRegistrarExists；未知注册方在签发与验签时返回 ErrRegistrarNotFound。
2. RequestBootstrap 要求设备标识非空，否则返回 ErrInvalidRequest；同一设备已有未完成请求时返回 ErrRequestPending；请求号与一次性随机数按设备请求顺序确定性生成，不得依赖时钟。
3. VoucherConfig.MaxOutstandingRequests 限制同时未完成的引导请求数；达到上限返回 ErrRequestBudget 且不生成请求；非正上限表示不限制。
4. IssueVoucher 要求请求存在且仍处于待签发状态，未知请求返回 ErrRequestNotFound；已有凭证的请求返回 ErrVoucherExists，已换取的请求返回 ErrRequestConsumed；未知注册方返回 ErrRegistrarNotFound。
5. 凭证必须绑定请求中的设备标识、请求号、一次性随机数与签发注册方标识，到期时刻由 VoucherConfig.VoucherTTL 决定；凭证号按签发顺序确定性生成，签名由注册方签名材料与上述绑定字段共同决定。
6. VerifyVoucher 用凭证中的注册方标识找到签名材料并重算签名；注册方未知或签名不一致分别返回 ErrRegistrarNotFound 与 ErrSignatureInvalid；验签不得修改凭证状态。
7. PresentVoucher 只接受已签发且未到期的凭证并转为已出示状态，重复出示按幂等处理；未知凭证返回 ErrVoucherNotFound，已换取返回 ErrVoucherRedeemed，已撤销返回 ErrVoucherRevoked。
8. RedeemVoucher 依次核对凭证存在、未到期、未撤销、未换取，再核对设备标识与一次性随机数；设备标识不符返回 ErrDeviceMismatch，随机数不符返回 ErrNonceMismatch，且失败不得改变凭证状态或签发证书。
9. 换取成功后凭证立即转为已换取并作废，请求转为已换取，设备获得证书；一张凭证只能换出一张证书，证书号按换取顺序确定性生成。
10. 凭证到期按当前时刻判断：到期凭证在 VoucherState 中报告为已到期，换取与出示都返回 ErrVoucherExpired；到期凭证不得续期。
11. RevokeVoucher 把已签发或已出示的凭证转为已撤销，重复撤销返回 nil；已换取的凭证返回 ErrVoucherRedeemed；撤销后换取返回 ErrVoucherRevoked。
12. Certificate 对没有证书的设备返回 false；Stats 报告注册方数、请求数、未完成请求数、凭证数、已换取数、已撤销数与证书数；快照必须保留请求号、凭证号、证书号计数与全部状态，恢复后继续按原顺序发号。Restore 遇到空载荷或无法识别的载荷返回 ErrBadSnapshot，现有状态不变。

硬约束：同一凭证的换取必须原子，只有一个调用能签出证书（并发/原子）；凭证号、请求号与证书号只增不减，恢复后不得重发旧号（快照/恢复）；未完成请求数受 MaxOutstandingRequests 约束，达到上限必须失败关闭（上限/预算）；凭证绑定设备、注册方与一次性随机数三者，任一不符即拒绝（失败关闭）。

请交回同一凭证重复换取前后的证书数量、设备身份不符时的拒绝结论，以及凭证到期前后的出示与换取结果。

## 运行方式

```bash
go test ./...
```
