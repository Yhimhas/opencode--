# SELFAGENT · 中文购物小票核验

本文的项目根目录指 [仓库](../README.md) 下的 `selfagent/`。从仓库根目录执行 `Set-Location .\selfagent` 后再运行下方命令。私有评测数据、模型权重、OCR 虚拟环境和本地凭据均不随仓库分发。

当前是 v4.0 固定流程 D 的可运行骨架，服务面向本机单用户。项目使用 Go、Gin、Eino Graph、独立 TypeScript OCR 服务和 PostgreSQL。无需 OpenCode、云端账号或模型密钥。

**OCR 已接入本地 RapidOCR，VLM 仍为测试替身。** OCR 服务对 PNG 和 JPEG 实际执行中文检测与识别，输出原文、四边形、置信度和字段位置。VLM 仅为 `testdata/normal.png` 和 `testdata/conflict.png` 提供固定响应。其他图片可看到真实 OCR 结果，缺少独立 VLM 证据时进入人工复核。

## 离线验证 VLM 接口

默认 `fixture` 直接查合成样本。`mock` 通过内存中的 OpenAI Compatible Chat Completions 请求和响应检查同一批样本，保留原有复核规则。两种模式都不访问 VLM 服务，不读取模型密钥。结果不能用于 B–D 组真实评测。

在项目根目录执行以下命令即可检查配置，无需启动 OCR、数据库或 API。Go 命令从当前进程环境读取参数。

```powershell
$env:VLM_MODE = 'mock'
go run ./cmd/vlmcheck
go test ./internal/provider ./internal/extract
```

默认使用[内嵌模拟配置](internal/provider/mock.jsonc)。要验证自己的 OpenCode JSONC，设置 `VLM_CONFIG_PATH` 后重新执行检查。原仓库的 `glm-4.5` 配置未声明图片输入，预期返回 `E_GLM_MODALITIES`。详见[配置与接口约定](docs/provider.md)。

本地运行 API 时，在同一终端设置 `VLM_MODE`。Compose 可在 `.env` 中选择 `VLM_MODE=mock` 后重建。用 `GET /healthz` 查看当前模式。要恢复默认行为，将 `VLM_MODE` 设为 `fixture` 并清空自定义路径和模型名。

### mock 预算和费用

固定 D 流程每票最多预留一次，默认 100 模拟分，受理后 20 秒内有效。首次请求前持久化调用 ID 和预留金额。并发竞争只有一次能成功，调用结果未知时冻结费用并送审。真实预算始终为 0。详见[费用记录、对账接口与验证结果](docs/mock-billing.md)。

## 单独运行 OCR

在项目根目录使用 Node.js 24.2+ 和 Python 3.13。已有 OCR 虚拟环境时可跳过安装。新环境执行以下两条安装命令，权重随依赖包安装，推理无需联网。

```powershell
python -m venv services/ocr/.venv
services/ocr/.venv/Scripts/python.exe -m pip install --only-binary=:all: -r services/ocr/requirements.txt
```

在第一个终端启动。该模式无需数据库、Go 服务或 API token。

```powershell
node services/ocr/server.ts
```

等到输出 `OCR listening` 后在第二个 PowerShell 终端执行。将图片路径替换为本地脱敏小票即可查看自己的识别结果。

```powershell
Invoke-RestMethod http://127.0.0.1:3000/healthz
$ocr = Invoke-RestMethod -Method Post -Uri http://127.0.0.1:3000/extract -ContentType application/octet-stream -InFile testdata/ocr/inline.png
$ocr.lines | Format-Table text,box,confidence
$ocr.fields | ConvertTo-Json -Depth 5
node scripts/eval-ocr.mjs
```

以上命令默认复测 [5 张合成样本](eval/README.md)，结果见 [合成定位报告](eval/ocr-report.html)。

## 第二周 A–D 离线对照

[逐票差异、误拦原因与模拟费用](eval/week2/mock.md)覆盖 5 张合成票和 42 张脱敏票的缺响应路径。合成票的 C、D 分别放行 3 张和 1 张。D 拦住了 O/0 错号，也将实付框错行的正确原值送审。无真实 VLM 调用，盲测继续封存。

```powershell
node scripts/week2/mock.mjs --verify
node scripts/week2/mock.mjs --check
```

第一条命令重新执行合成 mock 并与缓存回放对比，第二条只回放。实验增加的固定响应仅用于对照命令。

在仓库根目录执行 `npm run selfagent:faults` 可复测 [11 个异常场景](eval/week2/mock.md#异常回归)。D 组在放行前独立读取原图票号，支持数字和大写 `X/A/H/T` 混排。双路同错、读数冲突、字形不清或含 `O` 等未支持字符时送审，保留原值。

在 `selfagent/` 运行 `go test ./cmd/mockcompare -run TestThermalMock` 可离线复测褪色、模糊和混排票号。有私有数据及 OCR 缓存时，运行 `node scripts/week2/number.mjs --check` 核对[分组覆盖率](eval/week2/mock.md#票号原图校验)。两项均无需真实模型。

## 第二周字段映射与规则

[A 组实测和逐票结果](eval/week2/README.md) 使用新版 `receipt-v3` 映射和 `fixed-d-v2` 规则。开发集 74 / 90 个字段原值和位置均正确，19 / 30 张三项全对。4 处 P0S 票号混淆全部标记复核。9 张实付不可读的陷阱票均未填入实付。真实 VLM 暂缓，B、C、D 组没有实测结果。

```powershell
node scripts/week2/score.mjs --check
```

## 第一周真实小票基线

[CSIG 中文商超小票评测报告](eval/week1/README.md) 使用 30 张脱敏开发票、30 张封存盲测票及 12 张独立陷阱票。开发集有 79 / 90 个值能在对应 OCR 原文中找到，第一周映射只提取对 2 / 90。当时的离线扩展标签试验达到 73 / 90。盲测未运行。

缓存位于 Git 忽略的 `eval/private/csig-v1/`。已有缓存时，无需启动服务即可核对报告。

```powershell
node scripts/week1/score.mjs --check
node scripts/week1/compare.mjs --check
```

## 运行

### Docker Compose 持久化模式

在项目根目录用 PowerShell 生成本地配置，已有 `.env` 时保留原文件。也可按 [.env.example](.env.example) 手动填写，数据库密码使用随机十六进制字符串，避免 URL 转义问题。

```powershell
if (!(Test-Path -LiteralPath .env)) {
  @(
    "API_TOKEN=$([guid]::NewGuid().ToString('N'))"
    "POSTGRES_PASSWORD=$([guid]::NewGuid().ToString('N'))"
    "IMAGE_RETENTION=24h"
  ) | Set-Content -Encoding ascii .env
}
docker compose up --build -d
docker compose ps
```

API 只映射到本机 8080，OCR 和 PostgreSQL 使用容器内网。首次启动自动建表。可用 `docker compose stop` 停止，数据库保留在命名卷中。更改已有卷的密码需要同步调整数据库账号。

### 无 Docker 的本地模式

需要 Go 1.25+ 和上面的 OCR 环境。用 Docker Compose 章节的 `if` 块生成 `.env`。以下两个终端均从项目根目录启动。内存模式退出后任务丢失。

终端一运行 OCR 服务，若已启动可直接复用。

```powershell
node services/ocr/server.ts
```

终端二运行 Go 服务。应用从环境变量读取配置，Compose 模式自动传入。

```powershell
$env:API_TOKEN = (Get-Content .env | Where-Object { $_ -like 'API_TOKEN=*' }) -replace '^API_TOKEN=', ''
$env:STORE = 'memory'
$env:OCR_URL = 'http://127.0.0.1:3000'
$env:IMAGE_RETENTION = '24h'
$env:ALLOW_CLOUD = 'false'
$env:ENABLE_CORRECTION = 'false'
$env:MODEL_BUDGET_CENTS = '0'
go run -tags=nomsgpack ./cmd/api
```

### 验证服务

在另一个 PowerShell 终端执行。两种模式使用相同的测试。冒烟测试会写入五条合成任务，检查真实 OCR 的定位、缺字段送审、手工更正和幂等性。

```powershell
Invoke-RestMethod http://127.0.0.1:8080/healthz
node --env-file=.env scripts/smoke.mjs
```

## 试一次金额冲突

```powershell
$token = (Get-Content .env | Where-Object { $_ -like 'API_TOKEN=*' }) -replace '^API_TOKEN=', ''
$headers = @{ Authorization = "Bearer $token"; 'Idempotency-Key' = [guid]::NewGuid().ToString() }
$base = 'http://127.0.0.1:8080/jobs'
$job = Invoke-RestMethod -Method Post -Uri $base -Headers $headers -ContentType 'image/png' -InFile testdata/conflict.png
$url = "$base/$($job.id)"
do {
  Start-Sleep -Milliseconds 400
  $job = Invoke-RestMethod -Uri $url -Headers $headers
} while ($job.status -in 'pending','processing')
$job.state.assessment | ConvertTo-Json -Depth 6
```

原图中小计 188.00 元，实付 138.00 元。预期状态为 `waiting_review`，原因包含金额不一致、标签错误和证据不在同一行。核对图片后按当前版本更正，返回结果应为 `completed`。

```powershell
$body = @{
  version = $job.version
  action = 'correct'
  reason = '核对原图实付行'
  values = @{ date = '2026-12-20'; number = '000124'; paid_cents = 13800 }
} | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri "$url/review" -Headers $headers -ContentType 'application/json; charset=utf-8' -Body $body
```

### API 约定

除健康检查外均需 `Authorization: Bearer <API_TOKEN>`。同一 token 可访问本机全部任务。

| 方法与路径 | 行为 |
| --- | --- |
| `POST /jobs` | 直接发送 PNG 或 JPEG 二进制，指定相应 Content-Type 和 Idempotency-Key。上限 5 MiB、1200 万像素。落库后返回 202 和任务。同键同图返回原任务，同键异图返回 409。 |
| `GET /jobs/:id` | `state.ocr.lines` 保存文本区域，`state.ocr.fields` 给出对应字段和框。另含 VLM 输出、校验理由、复核记录和结果。 |
| `GET /jobs/:id/image` | 查看原图，过期后返回 404。 |
| `POST /jobs/:id/mock-reconcile` | 用原调用 ID 确认未知模拟费用。相同确认可重复提交，冲突提交返回 409。不会重跑识别或修改审批结果。 |
| `POST /jobs/:id/review` | JSON 必填 version、action、reason。confirm 接受当前 VLM 候选，correct 需完整 values，reject 拒绝。缺少候选时不能 confirm。过期或重复审批返回 409。 |
| `GET /jobs/:id/events` | SSE 推送状态快照，事件 ID 为任务版本号，可能跳过中间版本。断线先查询任务，再订阅。 |
| `GET /healthz` | API 存活检查。返回 `vlm` 模式与 `vlm_offline`，不代表 OCR 或数据库就绪。 |

## 测试和回放

```powershell
go test ./...
go vet ./...
node --test services/ocr/fields.test.ts scripts/eval-ocr.test.mjs scripts/week1/baseline.test.mjs scripts/week2/mock-score.test.mjs scripts/week2/mock-faults.test.mjs
```

默认跳过 PostgreSQL 测试。指定 `TEST_DATABASE_URL` 后，运行 `go test -p 1 -count=3 ./internal/store ./internal/workflow -run TestPostgres -v`。两个包共享任务队列，请串行运行。使用独立空测试库，测试会建表、领取任务并保留测试数据。

下面的脚本使用上面示例的任务地址。回放只读取本地快照，比较人工介入前的完整核验结果，不调用识别服务。快照可能含原文与复核理由，只使用合成或已脱敏输入。

```powershell
New-Item -ItemType Directory -Force data | Out-Null
Invoke-WebRequest -Uri $url -Headers $headers -OutFile "data/$($job.id).json"
go run ./cmd/replay "data/$($job.id).json"
```

[架构与扩展边界](docs/architecture.md)说明存储、恢复、识别适配及尚未验收的部分。[评测目录](eval/README.md)给出样本清单与 A–E 对照口径。
