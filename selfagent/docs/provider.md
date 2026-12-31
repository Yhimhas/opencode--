# SELFAGENT 离线 VLM 接口

配置沿用 [Yhimhas/opencode-- 的 GLM 声明](https://github.com/Yhimhas/opencode--/blob/54f86521d53270bd680ef1ba487c07592ac0cd1e/opencode-harness-kit/config/opencode.jsonc)。原仓库提供配置和检查脚本。SELFAGENT 用 Go 实现独立的请求与响应适配，无需安装 OpenCode 或运行其集成脚本。

## 两种运行模式

| VLM_MODE | 输入和输出 | 任务快照中的版本 |
| --- | --- | --- |
| `fixture`（默认） | 按原图摘要直接查找两个合成样本 | `fixture-vlm-v1` |
| `mock` | 将原图和固定提示词编码为 JSON，在内存中解码图片并查找相同样本，将模拟回复转换为票据证据 | `mock-chat-v1/glm/<id>` |

未登记图片返回 `no_fixture`，继续人工复核。两种模式都不会调用真实 VLM。即使本地已有模型权重或 API Key，服务也不会加载。未知模式直接拒绝启动。

## 配置

| 参数 | 默认值 | 用途 |
| --- | --- | --- |
| `VLM_CONFIG_PATH` | [内嵌 mock.jsonc](../internal/provider/mock.jsonc) | mock 可读取本地 JSONC，最大 256 KiB。进程只在启动时读取。 |
| `VLM_MODEL` | 配置根节点的 `model` | mock 可用 `glm/<id>` 覆盖选择，必须在配置中声明。 |
| `VLM_TIMEOUT` | `3s` | mock 的单次上下文超时，大于 0 且不超过 5 秒。工作流自身的截止时间优先。 |
| `VLM_MAX_TOKENS` | `512` | mock 输出上限，允许 1–2048。超过上限按截断处理并按已知模拟用量结算。 |
| `MOCK_BUDGET_CENTS` | `100` | 每张票的模拟费用上限，0–1000000 整数分。 |
| `MOCK_MAX_CALLS` | `1` | 固定 D 流程每票 0 或 1 次。0 表示禁止调用。 |
| `MOCK_JOB_TIMEOUT_SECONDS` | `20` | 从任务受理开始计算的模拟调用期限，1–3600 秒，包含排队及 OCR。 |
| `MOCK_RESPONSE_DELAY` | `0s` | 仅在 mock 已产生合成响应后延迟交付，0–10 秒，用于复测超时冻结。 |

API 仍要求显式设置 `ALLOW_CLOUD=false`、`ENABLE_CORRECTION=false`、`MODEL_BUDGET_CENTS=0`。独立命令 `go run ./cmd/vlmcheck` 无需设置这三项，但会拒绝冲突值。Compose 使用内嵌配置，不自动挂载宿主机文件。原生 Go 启动不会自动加载 `.env`。

从 `selfagent/` 目录执行一次带路径的预检，结束后恢复当前终端的环境变量。

```powershell
& {
  $oldMode = $env:VLM_MODE
  $oldPath = $env:VLM_CONFIG_PATH
  $oldModel = $env:VLM_MODEL
  try {
    $env:VLM_MODE = 'mock'
    $env:VLM_CONFIG_PATH = 'internal/provider/mock.jsonc'
    $env:VLM_MODEL = 'glm/mock-receipt'
    go run ./cmd/vlmcheck
  } finally {
    $env:VLM_MODE = $oldMode
    $env:VLM_CONFIG_PATH = $oldPath
    $env:VLM_MODEL = $oldModel
  }
}
```

校验仅针对 GLM 配置子集，忽略 Agent 路由，不执行变量替换。请提供无密钥的配置文件。检查通过只代表声明符合要求。

| 错误 | 检查项 |
| --- | --- |
| `E_JSON_PARSE` | JSONC 语法和字段类型。错误信息不回显原文。 |
| `E_GLM_NPM` | `provider.glm.npm` 须为 `@ai-sdk/openai-compatible`。这里只核对标识。 |
| `E_GLM_BASEURL` | `options` 中只允许 `baseURL`，值为 `https://open.bigmodel.cn/api/paas/v4`，允许末尾斜杠。禁止在此放入密钥。 |
| `E_GLM_MODEL` | 必须选择已登记的 `glm/<id>`。 |
| `E_GLM_MODALITIES` | 所选模型的 `modalities.input` 包含 `image` 和 `text`，`output` 包含 `text`。 |

## 请求与证据边界

1. [Chat 编解码](../internal/provider/chat.go) 使用一条 user 消息，包含文字提示和 PNG/JPEG 的 Base64 Data URL。只传同一原图，不传 OCR 结果。请求使用裸模型 ID、非流式、温度 0 和 `json_object`。只执行一次内存交换，无自动重试，无 HTTP 传输实现。
2. 回复上限 64 KiB，必须匹配请求模型、只有一条 assistant 答案且正常结束。拒答、截断、超时和格式错误均转换为固定错误码。原始请求、响应和凭据不会写入日志或任务快照。
3. [票据适配器](../internal/extract/vlm.go) 从 `scope` 和 `fields` 读取原值、标签、页码及原图像素框。仅接受日期、票号、实付和六种辅助金额。输出不得指定放行决定。坐标缺失时保留零框，由现有 Go 规则送审，不借用 OCR 坐标。
4. [模拟费用账本](mock-billing.md) 仅对 mock 模式生效。真实鉴权、传输、供应商计费和真实 B–D 对照均未启用。
