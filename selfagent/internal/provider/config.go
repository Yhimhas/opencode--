// Package provider handles the offline subset of the OpenCode GLM configuration
// and the OpenAI-compatible chat wire format. It has no network implementation.
package provider

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/jsonc"
	"selfagent/internal/billing"
)

const (
	Fixture        = "fixture"
	Mock           = "mock"
	baseURL        = "https://open.bigmodel.cn/api/paas/v4"
	maxConfigBytes = 256 << 10
)

//go:embed mock.jsonc
var example []byte
var modelID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$")

type Config struct {
	Mode      string
	Model     string // bare model ID sent in the chat envelope
	Timeout   time.Duration
	MaxTokens int
	MockDelay time.Duration
	Plan      billing.Plan
}

// Load accepts only local test modes. Missing limits keep the existing offline defaults.
func Load(get func(string) string) (Config, error) {
	var c Config
	for key, want := range map[string]string{"ALLOW_CLOUD": "false", "ENABLE_CORRECTION": "false", "MODEL_BUDGET_CENTS": "0"} {
		if v := get(key); v != "" && v != want {
			return Config{}, errors.New(key + " must be " + want + " in offline mode")
		}
	}
	c.Mode = get("VLM_MODE")
	switch c.Mode {
	case "", Fixture:
		if get("VLM_CONFIG_PATH") != "" || get("VLM_MODEL") != "" {
			return Config{}, errors.New("VLM_CONFIG_PATH and VLM_MODEL require VLM_MODE=mock")
		}
		c.Mode = Fixture
		return c, nil
	case Mock:
	default:
		return Config{}, errors.New("VLM_MODE must be fixture or mock")
	}
	c.Timeout = 3 * time.Second
	c.MaxTokens = 512
	if v := get("MOCK_RESPONSE_DELAY"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 || d > 10*time.Second {
			return Config{}, errors.New("MOCK_RESPONSE_DELAY must be 0..10s")
		}
		c.MockDelay = d
	}
	if v := get("VLM_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 5*time.Second {
			return Config{}, errors.New("VLM_TIMEOUT must be positive and at most 5s")
		}
		c.Timeout = d
	}
	if v := get("VLM_MAX_TOKENS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 2048 {
			return Config{}, errors.New("VLM_MAX_TOKENS must be 1..2048")
		}
		c.MaxTokens = n
	}
	data := example
	if path := get("VLM_CONFIG_PATH"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			return Config{}, errors.New("cannot open VLM_CONFIG_PATH")
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
		if err != nil || len(data) > maxConfigBytes {
			return Config{}, errors.New("VLM config unreadable or exceeds 256 KiB")
		}
	}
	id, err := selectModel(data, get("VLM_MODEL"))
	if err != nil {
		return Config{}, err
	}
	c.Model = id
	c.Plan = billing.Plan{Model: id, MaxTokens: c.MaxTokens, Budget: 100, MaxCalls: 1, MaxAgeSeconds: 20}
	for _, limit := range []struct {
		key      string
		dest     *int
		min, max int
	}{
		{"MOCK_BUDGET_CENTS", &c.Plan.Budget, 0, 1000000},
		{"MOCK_MAX_CALLS", &c.Plan.MaxCalls, 0, 1},
		{"MOCK_JOB_TIMEOUT_SECONDS", &c.Plan.MaxAgeSeconds, 1, 3600},
	} {
		if raw := get(limit.key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < limit.min || n > limit.max {
				return Config{}, errors.New("invalid " + limit.key)
			}
			*limit.dest = n
		}
	}
	return c, nil
}

// Intentionally ignore agent settings and unrelated providers. Never resolve
// OpenCode auth.json, environment substitutions or credentials.
func selectModel(data []byte, override string) (string, error) {
	var cfg struct {
		Model    string
		Provider struct {
			GLM struct {
				NPM     string
				Options map[string]json.RawMessage
				Models  map[string]struct {
					Modalities struct{ Input, Output []string }
				}
			}
		}
	}
	if json.Unmarshal(jsonc.ToJSON(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), &cfg) != nil {
		return "", errors.New("E_JSON_PARSE: invalid OpenCode JSONC")
	}
	p := cfg.Provider.GLM
	if p.NPM != "@ai-sdk/openai-compatible" {
		return "", errors.New("E_GLM_NPM: expected @ai-sdk/openai-compatible")
	}
	var endpoint string
	if len(p.Options) != 1 || json.Unmarshal(p.Options["baseURL"], &endpoint) != nil || strings.TrimSuffix(endpoint, "/") != baseURL {
		return "", errors.New("E_GLM_BASEURL: options must contain only the standard GLM baseURL")
	}
	if override != "" {
		cfg.Model = override
	}
	id, ok := strings.CutPrefix(cfg.Model, "glm/")
	model, declared := p.Models[id]
	if !ok || !modelID.MatchString(id) || !declared {
		return "", errors.New("E_GLM_MODEL: expected a declared glm/<id>")
	}
	m := model.Modalities
	if !slices.Contains(m.Input, "image") || !slices.Contains(m.Input, "text") || !slices.Contains(m.Output, "text") {
		return "", errors.New("E_GLM_MODALITIES: require image and text input and text output")
	}
	return id, nil
}
