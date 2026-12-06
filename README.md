# batch64-go-safety-auth-03

模块路径：`gsb/batch64-go-safety-auth-03`
包名：`task`
实现文件：`attribute_query_broker.go`
用例目录：`tests/`

## 题面

属性查询的应答里出现了请求列表之外的名字，也把请求方无权读取的属性一起带了出去；同一个查询标识再次提交时，系统重新签发了时间戳和签名，调用方无法把两次结果对齐；主体还没有完成确认，查询同样拿到了属性。需要把主体确认、请求属性、请求方身份与查询标识放进同一笔事务。需要在模块 gsb/batch64-go-safety-auth-03 的文件 attribute_query_broker.go 中实现包名 task、核心类型 AttributeQueryBroker 的属性查询中转：请求方凭据登记、属性授权、主体登记与确认、查询裁决、应答缓存与签名。

公开接口：NewAttributeQueryBroker(cfg BrokerConfig) *AttributeQueryBroker；Config() BrokerConfig；SetNow(now time.Time)；RegisterPeer(peerID string) error；GrantAttributes(peerID string, attributes []string) error；RegisterSubject(subjectID string, attributes map[string][]string) error；ConfirmSubject(subjectID, assertion string) error；Query(query AttributeQuery) (AttributeResponse, error)；Lookup(queryID string) (AttributeResponse, bool)；Stats() BrokerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 请求方、主体与查询标识都必须非空，空值返回 ErrInvalidRequest；请求方未登记返回 ErrPeerUnknown，主体未登记返回 ErrSubjectUnknown。
2. 主体属性在登记时按原顺序保存，登记后外部改动入参不得影响已保存内容；重复登记主体返回 ErrSubjectExists。
3. 主体确认必须携带非空断言；未确认的主体不得返回任何属性，返回 ErrSubjectNotConfirmed，且不产生应答记录。
4. 属性授权按请求方单独记录；未授权属性即使被请求也不能出现在应答中，已授权但主体不持有的属性同样不得补全。
5. 应答只包含请求列表中出现的属性，并按请求顺序输出；请求列表为空时返回空属性集，而不是主体全部属性。
6. 属性值保持登记时的原顺序，多值不得去重或重排。
7. 请求方身份以登记通道为准，请求内容里自带的身份字段不参与裁决，不能凭请求自称获得授权。
8. 同一查询标识只产生一份应答：请求内容一致时原样返回原属性、原签名与原签发时刻，即使中途时钟前进也不重新签发。
9. 同一查询标识被用于不同主体、不同请求方或不同属性列表时返回 ErrQueryConflict，原应答仍然保留，不得被覆盖。
10. 每次查询的请求属性条数受 MaxAttributesPerQuery 限制，非正上限表示不限制；超过上限返回 ErrQueryBudget，不查属性、不写缓存。
11. 签名必须覆盖查询标识、请求方、主体以及最终属性集合与值顺序；属性集合不同或顺序变化时签名必须不同。
12. 快照必须保留请求方、授权、主体属性与顺序、确认状态、应答缓存（含签名与签发时刻）与累计统计；恢复后重复查询仍返回原应答。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot，现有授权、确认与缓存保持不变。

硬约束：同一查询标识的并发提交只能产生一份应答，所有调用看到同一签名与同一签发时刻（并发/原子）；请求属性条数受上限约束，超限失败关闭且不写缓存（上限/预算）；应答缓存、确认状态与授权必须随快照往返，恢复后重复查询仍返回原签名（快照/恢复）。

请交回未授权属性被裁掉后的应答内容、同一查询标识两次提交的签名是否一致，以及恢复前后缓存应答的签发时刻对比。

## 运行方式

```bash
go test ./...
```
