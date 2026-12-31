package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"selfagent/internal/billing"
)

const maxImageBytes = 5 << 20
const maxReplyBytes = 64 << 10

var (
	ErrImage     = errors.New("invalid image")
	ErrResponse  = errors.New("invalid chat completion")
	ErrTruncated = errors.New("truncated chat completion")
)

// Transport exchanges Chat Completions JSON. Only an in-memory transport is wired.
type Transport interface {
	Exchange(context.Context, []byte) ([]byte, error)
}

type imageURL struct {
	URL string `json:"url"`
}
type part struct {
	Type  string    `json:"type"`
	Text  string    `json:"text,omitempty"`
	Image *imageURL `json:"image_url,omitempty"`
}
type message struct {
	Role    string `json:"role"`
	Content []part `json:"content"`
}
type request struct {
	Model       string            `json:"model"`
	Messages    []message         `json:"messages"`
	MaxTokens   int               `json:"max_tokens"`
	Temperature int               `json:"temperature"`
	Stream      bool              `json:"stream"`
	Format      map[string]string `json:"response_format"`
}
type reply struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Refusal string `json:"refusal,omitempty"`
}
type choice struct {
	Reason  string `json:"finish_reason"`
	Message reply  `json:"message"`
}

// Absent usage (including a missing zero-valued field) must not be treated
// as a confirmed charge of zero.
type wireUsage struct {
	Input  *int `json:"prompt_tokens"`
	Image  *int `json:"image_units"`
	Output *int `json:"completion_tokens"`
}

func (w *wireUsage) usage() *billing.Usage {
	if w == nil || w.Input == nil || w.Image == nil || w.Output == nil {
		return nil
	}
	return &billing.Usage{Input: *w.Input, Image: *w.Image, Output: *w.Output}
}

type completion struct {
	Usage   *wireUsage      `json:"usage,omitempty"`
	Model   string          `json:"model"`
	Choices []choice        `json:"choices"`
	Error   json.RawMessage `json:"error,omitempty"`
}

// On Windows a sub-tick deadline can pass before the timer wakes the cancel goroutine.
func DeadlineError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// Complete makes one attempt. Do not return provider-supplied messages as errors.
func Complete(ctx context.Context, c Config, transport Transport, prompt string, image []byte) (string, *billing.Usage, error) {
	if c.Mode != Mock || transport == nil {
		return "", nil, errors.New("offline chat disabled")
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	if err := DeadlineError(ctx); err != nil {
		return "", nil, err
	}
	mime := http.DetectContentType(image)
	if len(image) > maxImageBytes || (mime != "image/png" && mime != "image/jpeg") {
		return "", nil, ErrImage
	}
	url := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(image)
	req := request{Model: c.Model, MaxTokens: c.MaxTokens, Format: map[string]string{"type": "json_object"},
		Messages: []message{{Role: "user", Content: []part{
			{Type: "text", Text: prompt},
			{Type: "image_url", Image: &imageURL{URL: url}},
		}}},
	}
	body, err := json.Marshal(req)
	if err != nil {
		return "", nil, err
	}
	if err := DeadlineError(ctx); err != nil {
		return "", nil, err
	}
	raw, err := transport.Exchange(ctx, body)
	if deadlineErr := DeadlineError(ctx); deadlineErr != nil {
		return "", nil, deadlineErr
	}
	if err != nil {
		return "", nil, err
	}
	var out completion
	if len(raw) > maxReplyBytes || json.Unmarshal(raw, &out) != nil || out.Model != c.Model || len(out.Choices) != 1 || out.Error != nil {
		return "", nil, ErrResponse
	}
	item := out.Choices[0]
	if item.Reason == "length" {
		return "", out.Usage.usage(), ErrTruncated
	}
	if item.Reason != "stop" || item.Message.Role != "assistant" || item.Message.Refusal != "" || strings.TrimSpace(item.Message.Content) == "" {
		return "", out.Usage.usage(), ErrResponse
	}
	return item.Message.Content, out.Usage.usage(), nil
}

// Mock reads the actual serialized image, so the test path exercises both codecs.
// It never loads an SDK or sends anything to baseURL.
type MockTransport struct {
	Respond func(context.Context, []byte) (string, error)
	Delay   time.Duration
}

func (m MockTransport) Exchange(ctx context.Context, body []byte) ([]byte, error) {
	var r request
	if json.Unmarshal(body, &r) != nil || len(r.Messages) != 1 || len(r.Messages[0].Content) != 2 || r.Messages[0].Content[1].Image == nil || m.Respond == nil {
		return nil, ErrImage
	}
	prefix, data, ok := strings.Cut(r.Messages[0].Content[1].Image.URL, ",")
	if !ok || (prefix != "data:image/png;base64" && prefix != "data:image/jpeg;base64") {
		return nil, ErrImage
	}
	img, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, ErrImage
	}
	text, err := m.Respond(ctx, img)
	if err != nil {
		return nil, err
	}
	// Optional fault injection after receipt but before delivery of the response.
	if m.Delay > 0 {
		timer := time.NewTimer(m.Delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	u := billing.Estimate(len(r.Messages[0].Content[0].Text), len(img), (len(text)+3)/4)
	reason := "stop"
	if u.Output > r.MaxTokens {
		u.Output = r.MaxTokens
		reason = "length"
		text = ""
	}
	return json.Marshal(completion{Model: r.Model, Usage: &wireUsage{&u.Input, &u.Image, &u.Output}, Choices: []choice{{Reason: reason, Message: reply{Role: "assistant", Content: text}}}})
}
