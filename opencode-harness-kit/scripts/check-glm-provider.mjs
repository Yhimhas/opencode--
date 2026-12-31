import { existsSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"
import { fail, parseJsonFile } from "./lib/common.mjs"

const __dirname = dirname(fileURLToPath(import.meta.url))
const cfgPath = process.env.HARNESS_CONFIG_PATH || join(__dirname, "..", "config", "opencode.jsonc")
const npmKeyword = process.env.HARNESS_GLM_NPM_KEYWORD || "openai-compatible"
const baseUrlKeyword = process.env.HARNESS_GLM_BASEURL_KEYWORD || "bigmodel.cn"

if (!existsSync(cfgPath)) {
  fail("E_FILE_MISSING", `配置文件不存在: ${cfgPath}`)
}

const cfg = parseJsonFile(cfgPath, { jsonc: true, label: "opencode 配置" })
const glm = cfg?.provider?.glm
const baseURL = glm?.options?.baseURL
if (typeof glm?.npm !== "string" || !glm.npm.includes(npmKeyword)) {
  fail("E_GLM_NPM", "glm provider npm mismatch")
}
if (typeof baseURL !== "string" || !baseURL.includes(baseUrlKeyword)) {
  fail("E_GLM_BASEURL", "glm baseURL missing or invalid")
}

// Optional receipt preflight. Only inspect declarations, never load an SDK or credentials.
if (process.argv.includes("--vision")) {
  if (glm.npm !== "@ai-sdk/openai-compatible") {
    fail("E_GLM_NPM", "视觉检查要求 @ai-sdk/openai-compatible")
  }
  const endpoint = "https://open.bigmodel.cn/api/paas/v4"
  if (baseURL !== endpoint && baseURL !== endpoint + "/") {
    fail("E_GLM_BASEURL", "视觉检查仅接受智谱标准 HTTPS API 地址")
  }
  const id = typeof cfg.model === "string" && /^glm\/([^/\s]+)$/.exec(cfg.model)?.[1]
  if (!id || !Object.hasOwn(glm.models ?? {}, id)) {
    fail("E_GLM_MODEL", "默认模型必须在 provider.glm.models 中声明")
  }
  const { input, output } = glm.models[id]?.modalities ?? {}
  if (
    !Array.isArray(input) ||
    !input.includes("image") ||
    !input.includes("text") ||
    !Array.isArray(output) ||
    !output.includes("text")
  ) {
    fail("E_GLM_MODALITIES", "默认模型缺少图像与文本输入、文本输出的完整声明。未调用模型。")
  }
  console.log("GLM vision declarations OK (offline only)")
} else {
  console.log("GLM provider config OK")
}
