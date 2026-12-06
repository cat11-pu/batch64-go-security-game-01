# batch64-go-safety-other-02

模块路径：`gsb/batch64-go-safety-other-02`
包名：`task`
实现文件：`homomorphic_noise_budget_guard.go`
用例目录：`tests/`

## 题面

同态密文在乘法链上出现了三类越界：深度为零的密文仍被继续相乘，结果写进了密文表；噪声余量低于门限的密文被拿去相加，评估结果不可用；两个参数摘要不同的密文也能相加。另一侧，旋转与重线性化重复消耗同一把登记密钥，可用次数一直不变，自举在不匹配的密钥下也被放行。需要在模块 gsb/batch64-go-safety-other-02 的文件 homomorphic_noise_budget_guard.go 中实现包名 task、核心类型 HomomorphicNoiseBudgetGuard 的噪声预算守卫，把参数摘要、乘法深度、噪声余量与登记密钥收进同一条防护路径。

公开接口：NewHomomorphicNoiseBudgetGuard(params HomomorphicParams) *HomomorphicNoiseBudgetGuard；Params() HomomorphicParams；RegisterEvalKey(key EvalKey) error；Encrypt(id string, size int) (Ciphertext, error)；Add(leftID, rightID, outID string) (Ciphertext, error)；Multiply(leftID, rightID, outID string) (Ciphertext, error)；Rotate(id, outID string, bits int) (Ciphertext, error)；Relinearize(id, outID string) (Ciphertext, error)；Bootstrap(id, outID string) (Ciphertext, error)；Lookup(id string) (Ciphertext, bool)；Stats() NoiseStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

需要落地的行为：
1. 参数摘要必须非空；最大深度、新鲜噪声、噪声门限、乘法放大系数与密文长度上限都必须为正，新鲜噪声不得低于噪声门限，乘法放大系数必须大于一，不合法返回 ErrInvalidRequest。
2. 加密标识必须非空且唯一，重复返回 ErrCiphertextExists，长度超过上限返回 ErrSizeLimit；新鲜密文的深度为最大深度，噪声为新鲜噪声。
3. 所有运算的结果标识必须非空且不得与已有标识重名，重名返回 ErrCiphertextExists；失败不得写入半份密文。
4. 二元运算必须先核对两侧参数摘要，再检查深度与噪声；摘要不同返回 ErrParamMismatch，并且不再读取深度与噪声。
5. 深度为零的密文不得参与加法、乘法、旋转或重线性化，返回 ErrDepthExhausted，源密文保持不变。
6. 噪声余量低于门限的密文不得参与运算，返回 ErrNoiseFloor；乘法按登记放大系数消耗噪声余量，加法取两侧较小的余量。
7. 乘法在两侧较小的深度上再减一；加法不额外减少深度，两侧深度不同时取较小者作为结果深度；加法结果长度取两侧较大者，乘法结果长度取两侧之和。
8. 旋转消耗一把位数匹配的旋转密钥并把深度减一；重线性化消耗一把重线性化密钥但不改变深度；同类密钥按最高版本优先选取。
9. 密钥登记要求参数摘要与当前参数一致、版本为正、可用次数为正；旋转密钥的位数必须为正；同一类别、版本与位数重复登记返回 ErrKeyExists。
10. 匹配密钥不存在返回 ErrKeyNotFound，存在但可用次数耗尽返回 ErrKeyExhausted；密钥消耗与密文更新必须在同一步完成。
11. 自举只在噪声余量严格大于门限且自举密钥匹配时允许，消耗一次自举密钥并恢复最大深度与新鲜噪声；余量不足返回 ErrNoiseFloor。
12. 密文长度、最大深度与密钥可用次数都必须封顶；成功与拒绝分别计数；快照保留参数、密钥、密文与计数，恢复拒绝空载荷或损坏载荷并保持原状态。

硬约束：深度、噪声余量与密钥可用次数必须在同一步更新，不能先写密文再扣次数（原子性）；运算准入策略必须先核对参数摘要，再检查深度与噪声（顺序）；最大深度、密文长度与密钥次数都必须封顶，超出时失败关闭（上限/预算）；参数、密钥、密文与计数必须随快照往返，恢复后不得放宽任何上限（快照/恢复）。

验收：交回深度为零时再次相乘的拒绝结果、参数摘要不同的两密文相加的拒绝结果、一次旋转与一次重线性化后的密钥剩余次数，以及快照往返后的密文深度与噪声余量；随附检查要全绿，不许改检查，也不许按固定输入写死；实现只允许使用标准库，并发消耗密钥请自行回归。

## 运行方式

```bash
go test ./...
```
