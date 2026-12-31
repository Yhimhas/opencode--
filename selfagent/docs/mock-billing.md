# 第二周 · mock 调用账本

固定流程 D 每张票只有一次独立 VLM 抽取机会。当前仅模拟费用，真实模型调用次数和真实支出均为 0。模拟费用不能作为供应商报价或 B–D 对照实验的成本。

## 单票预算

```powershell
$env:VLM_MODE = 'mock'
$env:MOCK_BUDGET_CENTS = '100'
$env:MOCK_MAX_CALLS = '1'
$env:MOCK_JOB_TIMEOUT_SECONDS = '20'
go run ./cmd/vlmcheck
```

API 同时要求 `ALLOW_CLOUD=false`、`MODEL_BUDGET_CENTS=0`、`ENABLE_CORRECTION=false`。环境变量的有效范围见[配置说明](provider.md)。模拟单票额度取整数分，0 表示禁止消费。固定 D 不重试，次数上限可设 0 或 1。受理时固定模型、输出上限、模拟价格版本、费用上限、调用次数上限和截止时刻。等待队列和 OCR 会占用可用时间。模型阶段同时受任务期限、Worker 上下文和单次 `VLM_TIMEOUT` 约束。

在单用户环境中，`Idempotency-Key` 加相同原图返回同一任务。相同键换图返回 409。新键代表新任务，拥有独立额度。跨进程重启需使用 PostgreSQL，内存模式仅在当前进程内有效。

## 费率与字段

`mock-cny-v1` 用每 4 个 UTF-8 字节记一个模拟 token，向上取整。文本提示每 256 个模拟 token 计 1 分，图片每 64 KiB 计 1 分，输出每 256 个模拟 token 计 2 分。每项单独向上取整。请求前用输出上限预留，回复后按返回的用量结算。超长回复按上限截断并送审。未登记的图片只计输入与图片用量。

在已认证的 `GET /jobs/:id` 响应中查看 `state.mock_billing`。该对象与任务共用版本号，保存于 PostgreSQL 的 `jobs.state` 或内存任务快照。它记录单次调用的完整生命周期，无需新建计数表。

| 字段 | 含义 |
| --- | --- |
| `call_id`、`calls` | 已取得的调用资格 ID 和次数。跨越崩溃窗口时，取得资格不保证请求已经发出。 |
| `estimate`、`usage` | 预估上限和最终确认的输入、图片、输出用量。未知时省略实际用量。 |
| `reserved_cents` | 本次调用最初预留的模拟费用，结算后保留。 |
| `held_cents`、`charged_cents`、`available_cents` | 冻结、已确认和剩余额度。三项之和恒等于 `budget_cents`。 |
| `reserved_at`、`finished_at`、`reconciled_at` | 预留、结果处理和人工对账时间。 |
| `reason`、`result_sha256` | 固定原因码及本次提取结果或失败记录的摘要。 |

## 恢复和对账

- `ready` 进入模型节点后检查计划、期限、次数和余额。条件不满足则转为 `denied`，不发出模拟调用，票据转人工。
- `reserved` 在交换前通过任务版本和租约条件原子写入。竞争失败的一方不执行交换。响应已知时，结果和费用一起提交为 `settled`，差额立即释放。
- `unknown` 适用于超时、用量缺失或异常，以及恢复时只看到预留记录的任务。保留整笔预留和次数，不重发。即使图片已过期，仍会优先处置已有预留。
- `reconciled` 仅在确认未知费用后写入。对账不触发重读，不恢复调用次数，不改变业务复核决定。

本地操作者可用原 API 的 Bearer token 对一条 `unknown` 记录执行 `POST /jobs/:id/mock-reconcile`。请求必须携带该记录的 `call_id`。只对模拟数据使用以下两种确认方式，暂时无法查证时保持冻结。

```json
{"call_id":"<原调用 ID>","outcome":"charged","completion_tokens":50}
```

```json
{"call_id":"<原调用 ID>","outcome":"no_charge"}
```

确认计费时，服务按原输入、图片和确认的输出量计算费用，不接收直接填写的金额。`completion_tokens=0` 仍收输入费。只有确认未计费才全额释放。重复相同确认返回原结果，冲突的确认或错误调用 ID 返回 409，超出预留上限的用量返回 422。

## 验证

```powershell
go test -count=3 ./internal/billing ./internal/provider ./internal/extract ./internal/httpapi ./internal/workflow
go test -race -count=3 ./internal/workflow ./internal/httpapi ./internal/store
```

用独立空测试库设置 `TEST_DATABASE_URL` 后串行执行下面的命令。测试会创建任务、模拟租约和图片过期、断开并重新打开数据库连接。不要指向业务队列。

```powershell
go test -p 1 -count=3 -v ./internal/store ./internal/workflow -run TestPostgres
```

| 验证项 | 合成票据实测 |
| --- | --- |
| 默认额度 100 分 | 预留 6 分，结算 4 分，冻结 0 分，余额 96 分 |
| 仅剩 1 分、次数为 0 或已超时 | 均为 0 次调用，转人工 |
| 两个执行者同时争用 6 分额度 | 仅 1 次模拟调用，模拟丢失回复后 6 分全部冻结 |
| 8 个并发确认 | 任务版本只增加 1，确认 4 分，余额 2 分 |
| 模拟收到响应后写库失败 | 换 Worker 并重新打开 PostgreSQL 连接，租约和图片过期后仍不重发，保留原调用 ID |
| API 与 PostgreSQL 17.12 进程重启，连续 3 轮 | 每次保留同一个任务 ID、调用 ID、1 次调用记录和 6 分冻结额度。重复确认后累计结算 4 分，剩余 2 分。 |
| 已拒绝的票据随后确认未扣费 | 释放全部冻结额度，次数仍为 1，审批结果保持拒绝 |

### 复测进程重启

测试使用已有的本地 OCR 和 `testdata/normal.png`。请使用独立测试数据库。在 Windows 上，1 纳秒的超时可能早于系统处理取消信号的时刻。服务现在同时检查截止时刻。为了确保模拟服务已经收到请求，重启测试用可控的回复延迟触发超时。

1. 设置 `VLM_MODE=mock`、`MOCK_BUDGET_CENTS=6`、`VLM_TIMEOUT=100ms` 和 `MOCK_RESPONSE_DELAY=500ms`。按 [API 约定](../README.md) 提交合成票据，保留使用的幂等键。
2. 等待 `waiting_review`，检查账本的 `status=unknown`、`reason=vlm_timeout`、`held_cents=6` 和 `available_cents=0`。记录版本、任务 ID 和调用 ID。
3. 停止 API，重启测试数据库并保留数据。改用 `MOCK_BUDGET_CENTS=100`、`VLM_TIMEOUT=3s` 和 `MOCK_RESPONSE_DELAY=0s` 启动 API。用相同键和原图再次提交。比较整个账本，旧任务的额度仍为 6 分，调用次数仍为 1。
4. 连续两次发送上面的 `charged` 确认，指定 50 个模拟输出 token。两次返回的版本应相同，且只比对账前增加 1。确认账本已解冻、业务仍待复核。

以上是模拟账本和故障注入结果。未接入供应商凭据、真实账单查询、真实扣费或自动纠错。
