import test from "node:test"
import assert from "node:assert/strict"
import { mkdtempSync, writeFileSync, existsSync, rmSync } from "node:fs"
import { join, resolve } from "node:path"
import { tmpdir } from "node:os"
import { spawnSync } from "node:child_process"

const workspace = resolve(import.meta.dirname, "..", "..")
const harnessScripts = resolve(workspace, "opencode-harness-kit", "scripts")
const rootScripts = resolve(workspace, "scripts")

function runScript(scriptPath, env = {}, args = []) {
  return spawnSync(process.execPath, [scriptPath, ...args], {
    cwd: workspace,
    encoding: "utf8",
    env: { ...process.env, ...env },
  })
}

function tempDir(t, prefix) {
  const dir = mkdtempSync(join(tmpdir(), prefix))
  t.after(() => rmSync(dir, { recursive: true }))
  return dir
}

test("check-glm-provider: valid config passes", (t) => {
  const dir = tempDir(t, "harness-glm-ok-")
  const cfgPath = join(dir, "opencode.jsonc")
  writeFileSync(
    cfgPath,
    JSON.stringify({
      provider: {
        glm: {
          npm: "@ai-sdk/openai-compatible",
          options: { baseURL: "https://open.bigmodel.cn/api/paas/v4" },
        },
      },
    }),
    "utf8"
  )
  const result = runScript(join(harnessScripts, "check-glm-provider.mjs"), {
    HARNESS_CONFIG_PATH: cfgPath,
  })
  assert.equal(result.status, 0)
  assert.match(result.stdout, /GLM provider config OK/)
})

test("check-glm-provider: npm mismatch fails", (t) => {
  const dir = tempDir(t, "harness-glm-bad-")
  const cfgPath = join(dir, "opencode.jsonc")
  writeFileSync(
    cfgPath,
    JSON.stringify({
      provider: {
        glm: {
          npm: "@ai-sdk/openai",
          options: { baseURL: "https://open.bigmodel.cn/api/paas/v4" },
        },
      },
    }),
    "utf8"
  )
  const result = runScript(join(harnessScripts, "check-glm-provider.mjs"), {
    HARNESS_CONFIG_PATH: cfgPath,
  })
  assert.notEqual(result.status, 0)
  assert.match(result.stderr, /\[E_GLM_NPM\]/)
})

test("vision preflight accepts the mock declaration embedded by SELFAGENT", () => {
  const result = runScript(
    join(harnessScripts, "check-glm-provider.mjs"),
    { HARNESS_CONFIG_PATH: join(workspace, "selfagent", "internal", "provider", "mock.jsonc") },
    ["--vision"]
  )
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stdout, /offline only/)
})

test("vision preflight checks only the selected model and never prints config values", (t) => {
  const path = join(tempDir(t, "harness-vision-"), "opencode.jsonc")
  const check = (cfg) => {
    writeFileSync(path, typeof cfg === "string" ? cfg : JSON.stringify(cfg))
    const result = runScript(
      join(harnessScripts, "check-glm-provider.mjs"),
      { HARNESS_CONFIG_PATH: path },
      ["--vision"]
    )
    assert.doesNotMatch(result.stdout + result.stderr, /TEST_SECRET/)
    return result
  }
  const glm = {
    npm: "@ai-sdk/openai-compatible",
    options: { baseURL: "https://open.bigmodel.cn/api/paas/v4" },
    models: {
      demo: { modalities: { input: ["text", "image"], output: ["text"] } },
      text: { modalities: { input: ["text"], output: ["text"] } },
      empty: {},
    },
  }
  const cfg = { model: "glm/demo", provider: { glm } }
  const ok = check(cfg)
  assert.equal(ok.status, 0)
  assert.match(ok.stdout, /offline only/)
  for (const model of ["glm/text", "glm/empty", "glm/unknown", "other/demo", "glm/demo/extra"]) {
    const result = check({ ...cfg, model })
    assert.equal(result.status, 1)
    assert.match(result.stderr, /\[E_GLM_(MODEL|MODALITIES)\]/)
  }
  for (const baseURL of [
    "https://open.bigmodel.cn.example.org/api/paas/v4",
    "https://open.bigmodel.cn/api/paas/v4?key=TEST_SECRET",
    "https://open.bigmodel.cn/api/coding/paas/v4",
    "http://open.bigmodel.cn/api/paas/v4",
  ]) {
    glm.options.baseURL = baseURL
    const result = check(cfg)
    assert.equal(result.status, 1)
    assert.match(result.stderr, /\[E_GLM_BASEURL\]/)
  }
  assert.match(check('{"key":TEST_SECRET}').stderr, /\[E_JSON_PARSE\]/)
})

test("check-mcp-policy: invalid timeout fails", (t) => {
  const dir = tempDir(t, "harness-mcp-bad-")
  const policyPath = join(dir, "servers.json")
  writeFileSync(
    policyPath,
    JSON.stringify({
      version: 1,
      defaultMode: "deny",
      servers: {
        docs: {
          enabled: true,
          toolsAllow: ["fetch_url"],
          timeoutMs: 100,
        },
      },
    }),
    "utf8"
  )
  const result = runScript(join(harnessScripts, "check-mcp-policy.mjs"), {
    HARNESS_MCP_POLICY_PATH: policyPath,
  })
  assert.notEqual(result.status, 0)
  assert.match(result.stderr, /\[E_POLICY_TIMEOUT\]/)
})

test("validate-all: all checks pass", (t) => {
  const dir = tempDir(t, "harness-all-ok-")
  const cfgPath = join(dir, "opencode.jsonc")
  const policyPath = join(dir, "servers.json")
  writeFileSync(
    cfgPath,
    JSON.stringify({
      provider: {
        glm: {
          npm: "@ai-sdk/openai-compatible",
          options: { baseURL: "https://open.bigmodel.cn/api/paas/v4" },
        },
      },
    }),
    "utf8"
  )
  writeFileSync(
    policyPath,
    JSON.stringify({
      version: 1,
      defaultMode: "deny",
      servers: {
        docs: {
          enabled: false,
          toolsAllow: ["fetch_url"],
          timeoutMs: 5000,
        },
      },
    }),
    "utf8"
  )
  const result = runScript(join(harnessScripts, "validate-all.mjs"), {
    HARNESS_CONFIG_PATH: cfgPath,
    HARNESS_MCP_POLICY_PATH: policyPath,
  })
  assert.equal(result.status, 0)
  assert.match(result.stdout, /validate-all: OK/)
})

test("integrate: dry-run does not write target", (t) => {
  const targetRoot = tempDir(t, "harness-integrate-dry-")
  const result = runScript(
    join(rootScripts, "integrate-into-opencode.mjs"),
    { OPENCODE_SRC: targetRoot },
    ["--dry-run"]
  )
  assert.equal(result.status, 0)
  assert.match(result.stdout, /dry-run done/)
  assert.equal(existsSync(join(targetRoot, ".opencode", "opencode.jsonc")), false)
})

test("integrate: normal mode writes target config", (t) => {
  const targetRoot = tempDir(t, "harness-integrate-real-")
  const result = runScript(join(rootScripts, "integrate-into-opencode.mjs"), {
    OPENCODE_SRC: targetRoot,
  })
  assert.equal(result.status, 0)
  assert.equal(existsSync(join(targetRoot, ".opencode", "opencode.jsonc")), true)
  assert.equal(existsSync(join(targetRoot, ".opencode", "harness-mcp")), true)
})
