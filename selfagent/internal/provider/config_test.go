package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalModes(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string {
		if strings.Contains(k, "KEY") || strings.Contains(k, "AUTH") {
			t.Fatal("unexpected credential lookup")
		}
		return env[k]
	}
	if c, err := Load(get); err != nil || c.Mode != Fixture {
		t.Fatal(c, err)
	}
	env["VLM_MODE"] = "mock"
	c, err := Load(get)
	if err != nil || c.Model != "mock-receipt" || c.Timeout != 3*time.Second || c.MaxTokens != 512 {
		t.Fatal(c, err)
	}
	for k, v := range map[string]string{
		"VLM_MODE": "online", "ALLOW_CLOUD": "true", "MODEL_BUDGET_CENTS": "1", "ENABLE_CORRECTION": "true",
		"VLM_TIMEOUT": "10s", "VLM_MAX_TOKENS": "0", "VLM_MODEL": "glm/unlisted", "VLM_CONFIG_PATH": "missing.jsonc",
		"MOCK_MAX_CALLS": "2", "MOCK_BUDGET_CENTS": "-1", "MOCK_JOB_TIMEOUT_SECONDS": "0",
		"MOCK_RESPONSE_DELAY": "11s",
	} {
		env[k] = v
		if _, err := Load(get); err == nil {
			t.Errorf("accepted %s", k)
		}
		delete(env, k)
		env["VLM_MODE"] = "mock"
	}
}

func TestOpenCodeJSONC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.jsonc")
	data := `{
        // retained agent settings
        "agent":{"build":{"model":"glm/text"}},
        "provider":{"glm":{
          "npm":"@ai-sdk/openai-compatible",
          "options":{"baseURL":"https://open.bigmodel.cn/api/paas/v4/"},
          "models":{"text":{}, "demo":{"modalities":{"input":["image","text",],"output":["text"]}}},
        }},
        "model":"glm/text",
    }`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"VLM_MODE": "mock", "VLM_CONFIG_PATH": path, "VLM_TIMEOUT": "250ms", "VLM_MAX_TOKENS": "768"}
	get := func(k string) string { return env[k] }
	if _, err := Load(get); err == nil || !strings.Contains(err.Error(), "E_GLM_MODALITIES") {
		t.Fatal(err)
	}
	env["VLM_MODEL"] = "glm/demo"
	c, err := Load(get)
	if err != nil || c.Model != "demo" || c.Timeout != 250*time.Millisecond || c.MaxTokens != 768 {
		t.Fatal(c, err)
	}
	for _, tc := range []struct{ old, new, code string }{
		{"@ai-sdk/openai-compatible", "not-openai-compatible", "E_GLM_NPM"},
		{"bigmodel.cn", "bigmodel.cn.other", "E_GLM_BASEURL"},
		{"https://", "http://", "E_GLM_BASEURL"},
		{"v4/", "v4/?token=SECRET", "E_GLM_BASEURL"},
		{`"baseURL"`, `"apiKey":"SECRET","baseURL"`, "E_GLM_BASEURL"},
		{`"image"`, `"video"`, "E_GLM_MODALITIES"},
		{`"output":["text"]`, `"output":["image"]`, "E_GLM_MODALITIES"},
		{`"image"`, `SECRET`, "E_JSON_PARSE"},
	} {
		_, err := selectModel([]byte(strings.Replace(data, tc.old, tc.new, 1)), "glm/demo")
		if err == nil || !strings.Contains(err.Error(), tc.code) || strings.Contains(err.Error(), "SECRET") {
			t.Error(tc.code, err)
		}
	}
}
