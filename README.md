# batch64-go-safety-auth-04

模块路径：`gsb/batch64-go-safety-auth-04`
包名：`task`
实现文件：`scim_schema_arbiter.go`
用例目录：`tests/`

## 题面

替换请求把只在创建时允许出现的属性改掉后仍然成功；两个资源同时写入同一个唯一值，两边都被告知保存成功；读取应答里带出了声明为永不返回的属性。写入校验只看被改字段，没有按完整资源裁决。需要在模块 gsb/batch64-go-safety-auth-04 的文件 scim_schema_arbiter.go 中实现包名 task、核心类型 ScimSchemaArbiter 的资源模式裁决：属性模式登记、创建、替换、补丁、读取裁剪、删除与唯一性占位。

公开接口：NewScimSchemaArbiter() *ScimSchemaArbiter；SetNow(now time.Time)；DefineAttribute(spec AttributeSpec) error；Create(attributes map[string]string) (Resource, error)；Replace(id string, attributes map[string]string) (Resource, error)；Patch(id string, operations []PatchOp) (Resource, error)；Get(id string) (Resource, bool)；Delete(id string) error；Stats() ScimStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 属性路径不能为空，可变性、唯一性与返回策略只能取模式里声明的取值；重复路径返回 ErrAttributeExists，非法声明返回 ErrInvalidRequest 且不写入模式。
2. 写入中出现模式未声明的路径返回 ErrUnknownAttribute，整单拒绝，不能静默丢弃或部分保存。
3. 只读属性出现在创建、替换或补丁请求中必须拒绝，返回 ErrMutationForbidden，它代表服务端保留的权限，不能当作未提供。
4. 不可变属性只在创建时允许出现；替换或补丁中出现即返回 ErrImmutableAttribute，即使值与已保存值相同也拒绝。
5. 唯一属性在提交前必须全局占位；声明为 server 的唯一性在删除资源后释放，声明为 global 的唯一性在删除后仍被占用，值不得再次使用。
6. 唯一性比较按属性声明的大小写语义执行：区分大小写的属性按原值比较，不区分大小写的属性折叠后比较；冲突返回 ErrUniquenessConflict。
7. 替换是整单操作：先按新属性集合校验不可变、只读与唯一性，任一失败则资源、版本与占位全部不变。
8. 补丁按操作顺序应用；路径未知、只读或不可变时整单拒绝，已应用的前序操作必须回滚，版本只在成功时加一。
9. 补丁即使只改一个属性，也必须按合并后的完整资源校验全部不可变与唯一性，不能只看被改字段。
10. 返回策略为永不返回的属性不得出现在创建、替换、补丁与读取的任何应答中；默认与始终返回的属性按声明输出。
11. 资源标识由发号器生成且不复用，删除后再创建必须得到新标识；版本从 1 开始，每次成功替换或补丁加一。
12. 快照必须保留模式、资源、版本、唯一性占位（含 global 的历史占用）、发号计数与统计；恢复后占位与历史值仍然生效。Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot，现有模式、资源与占位保持不变。

硬约束：同一唯一值被并发创建时只能有一个成功，其余返回冲突且不留下半个资源（并发/原子）；替换与补丁必须整单成功或整单失败，失败时版本与占位不变（原子）；模式、资源版本、唯一性占位与发号计数必须随快照往返，恢复后 global 占位不得被重新发放（快照/恢复）。

请交回不可变属性被拒后资源的版本与内容、同一唯一值并发创建的成功计数，以及恢复后历史唯一值是否仍被占用。

## 运行方式

```bash
go test ./...
```
