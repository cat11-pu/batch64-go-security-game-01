# batch64-go-safety-auth-02

模块路径：`gsb/batch64-go-safety-auth-02`
包名：`task`
实现文件：`name_id_policy_arbiter.go`
用例目录：`tests/`

## 题面

服务方明确只接受某一种名称标识格式，认证请求给出集合之外的值时，系统却回退到默认格式继续签发；标识被禁止新建时仍然凭空生成了一个；同一个主体在两个服务方之间拿到格式不符的旧标识，调用方无法判断应当拒绝还是复用。裁决逻辑没有把请求格式与服务方格式集合、允许创建标志和既有标识放在一起。需要在模块 gsb/batch64-go-safety-auth-02 的文件 name_id_policy_arbiter.go 中实现包名 task、核心类型 NameIdPolicyArbiter 的名称标识策略裁决：服务方格式集合登记、主体登记、标识申请、既有标识查询、撤销与全局唯一发号。

公开接口：NewNameIdPolicyArbiter(cfg NameIdPolicyConfig) *NameIdPolicyArbiter；Config() NameIdPolicyConfig；SetNow(now time.Time)；RegisterService(serviceID string, formats []string) error；RegisterPrincipal(principalID string) error；RequestIdentifier(serviceID, principalID string, policy NameIdPolicy) (NameIdentifier, error)；Lookup(serviceID, principalID string) (NameIdentifier, bool)；RevokeIdentifier(serviceID, principalID string) error；Stats() NameIdStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 服务方标识与主体标识都必须非空；服务方必须至少声明一个格式，空白集合或集合内出现空值返回 ErrInvalidRequest；重复登记分别返回 ErrServiceExists 与 ErrPrincipalExists。
2. 申请要求服务方与主体都已登记，服务方先于主体判定，未登记分别返回 ErrServiceUnknown 或 ErrPrincipalUnknown。
3. 策略格式为空时按服务端默认格式处理，不得视为任意格式，也不得跳过格式交集判断。
4. 解析出的格式不在该服务方声明的集合内时返回 ErrFormatUnsupported，不能回退默认格式，也不能写入任何标识。
5. 既有标识存在且格式与本次解析结果一致时直接返回原标识，保留原值、原签发时刻与原代号，即使允许创建为假也照常返回。
6. 既有标识存在但格式不一致时返回 ErrIdentifierFormatMismatch，不能把格式不符的旧标识交给调用方。
7. 无既有标识且允许创建为假时返回 ErrCreationForbidden，不新建标识，也不留下任何占位记录。
8. 无既有标识且允许创建为真时新建标识：值必须全局唯一，代号从 1 开始；撤销后重新创建代号加一，新值不得等于任何历史值。
9. 同一主体在同一服务方只保留一个标识；不同主体之间、不同服务方之间的标识值都必须不同，不能靠拼接主体标识冒充唯一。
10. 撤销成功后 Lookup 必须为假，撤销计数加一；撤销不存在的标识返回 ErrIdentifierNotFound，其他标识保持不变。
11. 快照必须保留服务方格式集合、主体、全部标识、代号与发号计数；恢复后既有标识原样返回，下一次新建不得复用历史值，撤销计数保持一致。
12. Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot，现有服务方、主体与标识保持不变。

硬约束：同一服务方同一主体的并发申请只能产生一个标识，所有调用返回同一个值与同一签发时刻（并发/原子）；服务方格式集合、标识值、代号与发号计数必须随快照往返，恢复后不得把历史值重新发放（快照/恢复）；标识值只由发号顺序决定，不受登记顺序影响（确定性）。

请交回不支持格式被拒绝后状态是否变化、禁止新建时的失败结论，以及撤销前后同一主体拿到的代号与值差异。

## 运行方式

```bash
go test ./...
```
