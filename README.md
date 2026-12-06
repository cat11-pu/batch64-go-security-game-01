# batch64-go-safety-sys-01

模块路径：`gsb/batch64-go-safety-sys-01`
包名：`task`
实现文件：`opath_handle_admission.go`
用例目录：`tests/`

## 题面

仅路径方式打开的句柄原本只应保存路径解析结果，实际却能被当成普通句柄读取文件；打开后目标被替换成另一个 inode，派生操作仍按旧结论放行；建立硬链接时也没有核对属主与目标目录写权限。审计事件显示，同一句柄在多次派生中复用了打开时的权限判断。范围是 gsb/batch64-go-safety-sys-01 的 opath_handle_admission.go，包名 task，核心类型 OpathHandleAdmission，负责节点表、仅路径句柄、按操作类别重检权限和身份失效。

公开接口：NewOpathHandleAdmission(cfg AdmissionConfig) *OpathHandleAdmission；Config() AdmissionConfig；PutNode(node Node) error；RemoveNode(path string) error；Resolve(path string) (Node, error)；OpenPath(path string) (Handle, error)；ChDir(handleID string) error；OpenChild(handleID, name string, wantRead bool) (Handle, error)；Exec(handleID string) error；Link(actor, handleID, targetDirHandleID, linkName string) error；Read(handleID string) ([]byte, error)；BindReadWrite(handleID string) (ReadWriteHandle, error)；Stats() AdmissionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 节点路径必须是绝对路径并规范化，inode 必须为正，属主不能为空；同一路径同一 inode 的再次登记只更新权限，同一路径不同 inode 视为替换，节点数超过 MaxNodes 返回 ErrTableFull。
2. OpenPath 要求路径存在且每一级祖先目录都有搜索权限，目标本身不要求读权限；路径层级超过 MaxPathDepth 返回 ErrPathTooDeep，未知路径返回 ErrPathNotFound。
3. 仅路径句柄只保存路径、inode 与目录标记，不授予任何读写能力；句柄标识非空且互不相同。
4. 对仅路径句柄调用 Read 或 BindReadWrite 一律返回 ErrNotReadable，即使目标权限允许读也不能放行。
5. 每次派生操作都必须重新解析路径并核对 inode 与目录标记；目标被替换、被移除或身份不一致时返回 ErrHandleStale，且不得继续使用打开时的权限结论。
6. ChDir 要求句柄指向目录且当前节点有搜索权限；目标不是目录返回 ErrNotDirectory，缺少搜索权限返回 ErrPermissionDenied。
7. OpenChild 要求句柄指向目录、目录有搜索权限、子项存在；wantRead 为真时子项还要有读权限；成功后返回子项的新仅路径句柄，仍不授予读取。
8. Exec 要求句柄指向非目录且当前节点有执行权限；目录返回 ErrNotRegular，缺少执行权限返回 ErrPermissionDenied。
9. Link 要求调用者等于源节点属主、目标目录句柄有写权限、源不是目录、链接名是单段且尚未存在；调用者不是属主返回 ErrNotOwner，源是目录返回 ErrNotRegular，成功后目标目录下出现同 inode 的硬链接。
10. 每个句柄的派生操作次数受 MaxDerivedOps 限制，超过返回 ErrOpBudget；每次派生都重新检查权限，不允许复用打开时或上一次的结论。
11. 权限表与身份核对必须原子完成；并发替换 inode 与派生操作只能得到成功或 ErrHandleStale，不得出现半放行。
12. 快照保留节点表、句柄身份、派生计数和统计；恢复后旧句柄按原 inode 核对，格式不符返回 ErrBadSnapshot 且现有状态不变。

硬约束：句柄身份核对与派生操作放行必须在同一步完成；每次派生都必须重新检查权限，不得复用打开时的结论；单句柄派生操作数、节点数与路径深度都必须封顶；同一句柄的并发派生必须保持计数准确且不重复放行。

请交回无读权限目录打开后的派生读取结果、inode 替换后各派生操作的错误分布，以及硬链接建立后新旧路径的 inode 对照。

## 运行方式

```bash
go test ./...
```
