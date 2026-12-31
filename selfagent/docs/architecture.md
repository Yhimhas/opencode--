# 固定流程 D 的模块边界

```mermaid
flowchart TD
    Client[本地客户端] -->|提交、查询、复核、SSE| API[Gin]
    API --> Store[(任务快照和独立原图表)]
    Worker[Go Worker] -->|领取任务和保存阶段| Store
    Worker --> OCR[Eino 节点一 · OCR]
    OCR -->|原图| TS[TypeScript OCR 服务]
    TS -->|原图字节| Py[Python 常驻进程 · RapidOCR + ONNX Runtime]
    Py -->|文字、坐标、置信度| TS
    TS -->|字段证据| OCR
    OCR --> VLM[Eino 节点二 · VLM]
    VLM -->|fixture| Fixture[本地固定响应]
    VLM -->|mock| Chat[内存 Chat Completions]
    Chat -->|同一原图| Fixture
    Fixture --> VLM
    VLM --> Rules[Eino 节点三 · Go 规则]
    Rules -->|通过或等待复核| Store
```

| 路径 | 责任 |
| --- | --- |
| `cmd/api` | 检查配置，装配服务、存储和 Worker，处理退出信号。 |
| `internal/httpapi` | Gin、Bearer 认证、图片校验、复核与 SSE。 |
| `internal/workflow` | Eino 图、执行超时、定期领取任务与清理过期图片。 |
| `internal/extract` | 定义 Reader 接口，实现 OCR HTTP 客户端、固定响应与离线 Chat 票据适配器。 |
| `internal/provider` | 读取 OpenCode JSONC，校验模型声明并在内存中编解码 Chat Completions 数据。 |
| `internal/billing` | 管理每票模拟预留、冻结、结算及对账，账本与任务状态一起保存。 |
| `cmd/vlmcheck` | 无需服务或凭据即可检查离线 VLM 配置。 |
| `services/ocr` | Node.js 24 提供本地 HTTP 接口与字段映射，Python 子进程常驻内存执行 CPU 推理。 |
| `internal/receipt` | 领域类型、归一化、核验规则与人工决定。无网络和数据库依赖。 |
| `internal/store` | 内存和 pgx 两种实现，建表脚本随 Go 二进制嵌入。 |
| `cmd/replay` | 对已存的双路结果重跑同一套规则。 |

## 状态与写入

1. `pending` 保存任务、幂等键、输入摘要、规则版本和原图。PostgreSQL 以同一事务提交任务和图像。
2. `processing` 使用 30 秒租约，单次处理超时 20 秒。数据库通过 `FOR UPDATE SKIP LOCKED` 领取，写入时核对状态、版本和租约。OCR 和 VLM 顺序执行，各自只读原图，每一步单独保存。
3. 任一证据缺失、超出模板、定位失败或两路矛盾进入 `waiting_review`。复核人可以确认、更正或拒绝，旧版本写入失败。原判定与最终结果分别保存。
4. `completed` 或 `rejected` 为终态。当前实现把结果、复核和状态放在同一行原子更新。SSE 从数据库读取快照。尚无独立、可重放的事件表。
5. PostgreSQL 模式重启后重新领取过期任务，并跳过已保存的识别结果。仅领取当前规则版本，旧版本待人工检查。复核等待点由任务状态实现，尚未接入 Eino 原生 checkpoint。内存模式仅供开发。

原图到期立即拒绝读取，Worker 约每分钟清理一次过期图像。字段原文、候选与复核记录仍保留在任务表中。默认不打印图片、字段或 token。当前仅供本地合成数据使用。

## OCR 接口与证据

`POST /extract` 接受 PNG 或 JPEG 原图字节。服务默认使用 `rapidocr`，绑定本机 3000，Compose 中仅供容器内网访问。OCR 接口不做用户认证，请保持在本机或隔离内网。原始文本和字段只出现在响应和任务快照里，日志不输出图片、文字或凭据。

| 数据项 | 说明 |
| --- | --- |
| `version` | RapidOCR、PP-OCRv6 small、ONNX Runtime 和字段映射版本。 |
| `lines[]` | 原始检测区域，含 text、四点 quad、外接 box 和行级 confidence。一个视觉行可以有多个区域。 |
| `fields.date / number / paid` | 原值 raw、标签 label、页码 page、数值所在行的置信度和位置。缺证据时省略该字段。 |
| `line_index / label_line_index` | 两个从 0 开始的索引，分别指向数值和标签的原始检测区域。同行合框时索引相同。 |
| `detection_box / box` | 初始数值框与收紧留白后的字段框。原图左上角为原点，单位为像素，依次为 x、y、宽、高。按文件存储方向解码，不自动旋转 EXIF。 |
| `scope` | 当前仅按固定标签是否齐全及退款、外币等关键词保守筛选，无法全面判别模板、币种和页数。 |
| `fields.received / due / total / change / subtotal / discount` | 可选的实收、应收、总额、找零、小计和优惠证据。每项保留原值和来源位置。 |
| `issues` | 辅助金额的标签冲突或取值失败。Go 在核验时合并这些复核原因。 |

第二周的 `receipt-v3` 对齐多个日期、单号和付款标签，同一行遇下一个标签即停止找值。唯一无标签完整日期可作为候选，标签保留为空并送审。仅带“销售时间”的两位年份按 20xx 处理。金额使用整数分，关系校验只比较已有字段。实收替代实付须有两位小数和零找零，自动通过还需应收或总额支持。详见[第二周实测](../eval/week2/README.md)。

D 组使用 `fixed-d-v3`，A 组单路诊断维持 `fixed-d-v2`。Worker 只领取当前版本任务。升级前应使用原版本处理完已接收任务，旧版任务不自动迁移，旧快照需匹配原版本回放。

只有双路原有检查全部通过，才运行[独立票号校验](../internal/receipt/number.go)。校验器只接收原图、像素尺寸及 OCR 票号框。它结合固定阈值的数字读数与[热敏票的多阈值字形读数](../internal/receipt/thermal.go)，检查首尾是否完整。出现冲突或无法辨认就转人工复核。校验器不请求模型，也不改写原值或候选。

若两路已落库而最终判定前进程退出，Worker 重新读取原图核验，不重发已提交的请求。图片已过期则以 `image_expired` 送审。任务快照回放使用 `state.number_evidence` 保存的版本、输入框和读数，不重新取图。`digits` 保留原字段名，旧版 `digit-mask-v1` 仅支持数字，`glyph-mask-v2` 还支持大写 `X/A/H/T`。证据缺失、版本未知或输入框改变时不能自动通过。

### 一次识别的边界

- `server.ts` 限制 5 MiB，单进程同一时间只接收一个任务，并发超出时返回 503。`rapidocr.ts` 通过带长度前缀的管道发送原图，读取逐行 JSON。没有临时图片或任意文件路径接口。
- `worker.py` 启动时核对三个本地模型的 SHA-256 并预热。只接受单帧 PNG、JPEG，最多 1200 万像素，短边至少 16 像素，长短边比例不超过 8。尺寸限制用于控制检测阶段的内存占用。HTTP 422 表示图片无法解码或超出 OCR 范围；没有文字返回 HTTP 200 和 `no_text`。
- `fields.ts` 对每个标准标签只取唯一匹配。分栏时要求右侧同行仅有一个值；同一检测区域内需有对应字符框。重名、多候选、实付空值和跨行均不猜值，保留原始文字供复核。日期、金额、编号的最终规则由 Go 执行。
- 对深色字浅色背景，使用 Otsu 阈值在原始检测区域内定位前景并保留 1 像素边距。低对比度、极端前景比例或裁剪过多时保留初始框。Go 核对原文、来源索引、行关系、原图边界、四边形与数值框包含关系。
- 模型失败不会回退到旧的预设 OCR。仅在显式设置 `OCR_ENGINE=fixture` 时可单独回归旧适配器，A 组评测拒绝这类响应。单次推理超过 13 秒会终止工作进程，避免将迟到响应交给后续图片。Compose 已配置失败重启，直接运行时需手动重启 OCR。Go 客户端等待上限 15 秒。

## 下一阶段

- [VLM 接口](provider.md) 已接入离线实现。当前只接受云调用关闭、真实预算 0、纠错关闭的配置。[模拟账本](mock-billing.md) 使用任务版本和租约保护预留。恢复时已预留但缺结果的请求转为费用未知，禁止自动重发。真实服务仍需供应商授权、计价上界、账单查证和外发脱敏。
- 评测后再引入 E 分支。仅对可补证情况开放局部重读和增强识别，最多两轮，始终重跑同一套 Go 规则。禁止模型直接决定放行。暂不引入 Redis、多 Agent 或 MCP。

## 验收范围

本骨架包含规则单测、存储契约测试、阶段复用测试、接口冒烟脚本和离线回放。已完成本地 OCR、合成回归、模拟预算验证与 [真实脱敏票据 A 组基线](../eval/week1/README.md)。盲测集保持封存，独立标注复核、真实 VLM、E 分支、完整审计及全部 F1–F7 故障验收仍待完成。
