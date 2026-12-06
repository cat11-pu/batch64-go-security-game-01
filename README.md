# batch64-go-safety-sys-09

模块路径：`gsb/batch64-go-safety-sys-09`
包名：`task`
实现文件：`fscrypt_policy_inheritance.go`
用例目录：`tests/`

## 题面

加密目录里的文件在密钥撤除后仍被读出明文；新建文件没有沿用父目录的策略标识；已有条目的目录被换上了另一把密钥，目录内条目从此分属两个策略。需要在模块 `gsb/batch64-go-safety-sys-09` 的文件 `fscrypt_policy_inheritance.go` 中实现包名 `task`、核心类型 `FscryptPolicyInheritance` 的目录加密策略：目录创建、策略设置与继承、密钥环增删、打开解析、改名约束与快照恢复。

公开接口：NewFscryptPolicyInheritance(cfg CryptoConfig) *FscryptPolicyInheritance；Config() CryptoConfig；CreateDir(path string) error；AddKey(keyID string) error；RemoveKey(keyID string) error；SetPolicy(path string, policy Policy) error；CreateFile(path string) error；RemoveFile(path string) error；Rename(oldPath, newPath string) error；OpenFile(path string) (OpenResult, error)；DirStatus(path string) (DirStatus, bool)；FileStatus(path string) (FileStatus, bool)；KeyStatus(keyID string) (KeyStatus, bool)；Stats() CryptoStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 路径必须非空、以斜杠分段且不含空段、点段或首尾斜杠；目录深度超过 MaxPolicyDepth 返回 ErrDepthExceeded；同一路径已存在返回 ErrPathExists，父目录不存在返回 ErrPathNotFound。
2. 新建目录时父目录条目数加一并被封存；父目录已有策略时子目录继承同一策略，子目录自身保持未封存。
3. 密钥标识必须非空；重复添加仍可用的密钥返回 ErrKeyExists；密钥记录总数超过 MaxKeys 返回 ErrKeyBudget；撤除后重新添加同名密钥恢复可用并得到递增代号。
4. RemoveKey 对未知或已不可用的密钥返回 ErrKeyNotFound；撤除只把密钥置为不可用，记录与代号保留。
5. SetPolicy 要求目录存在、密钥标识非空、Mode 不超过 3、Flags 不超出 MaxFlags，且密钥当前可用，否则分别返回 ErrInvalidRequest 或 ErrKeyUnavailable。
6. 策略只能设置在未封存且没有条目的目录上；目录出现过条目后被封存，任何更换策略的请求返回 ErrDirNotEmpty；空且未封存的目录允许更换策略。
7. 新建文件要求父目录存在；父目录有条目后封存；父目录有策略时必须先用可用的密钥打开，文件继承父目录的策略标识。
8. RemoveFile 只移除普通文件并减少父目录条目数，不得解除父目录封存；未知路径返回 ErrPathNotFound。
9. Rename 只接受普通文件，目标父目录必须存在且目标路径不存在；源文件与目标目录的策略标识必须一致，跨不同策略的改名返回 ErrPolicyMismatch 且两端都不变化。
10. OpenFile 对无策略文件直接放行并标记未加密；有策略文件先解析策略再查密钥，密钥不可用时返回 ErrKeyUnavailable、Allowed 为 false 并累计一次拒绝，不返回任何明文内容；放行时返回密钥代号。
11. DirStatus 返回路径、策略、封存标记、条目数与深度；FileStatus 返回路径与策略；KeyStatus 返回可用标记与代号；Stats 汇总目录数、加密目录数、文件数、密钥数、可用密钥数与拒绝打开次数，供审计核对。
12. 快照必须保留目录树、每个目录的策略与封存标记、文件的继承策略、密钥可用性与代号；恢复后策略隔离不得改变，已不可用密钥不得复活，拒绝次数继续累计；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：策略设置与目录空判定必须在一步内完成，并发设置与创建只能看到完整旧策略或完整新策略（并发/原子）；密钥撤除必须先置为不可用再拒绝新的打开，已放行的打开不受后续撤除影响（顺序）；目录深度、密钥数量与单策略标志位都封顶，越界必须失败关闭（上限/预算）；快照往返保留策略、封存标记与密钥代号，恢复后不得把已封存目录重新开放（快照/恢复）。

请交回已加密目录新建文件后的策略标识、撤除密钥后打开文件的结论，以及跨策略改名被拒时两端目录的条目数。

## 运行方式

```bash
go test ./...
```
