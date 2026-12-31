package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type exchange func(context.Context, []byte) ([]byte, error)

func (f exchange) Exchange(ctx context.Context, data []byte) ([]byte, error) { return f(ctx, data) }

// Model a timer that has expired before the cancellation goroutine runs.
type pendingTimer struct{ context.Context }

func (pendingTimer) Deadline() (time.Time, bool) { return time.Unix(1, 0), true }

func TestElapsedDeadlineWithoutCancelSignal(t *testing.T) {
	ctx := pendingTimer{t.Context()}
	if ctx.Err() != nil || !errors.Is(DeadlineError(ctx), context.DeadlineExceeded) {
		t.Fatal("elapsed clock deadline was ignored")
	}
	c := Config{Mode: Mock, Model: "demo", MaxTokens: 512, Timeout: time.Nanosecond}
	send := exchange(func(context.Context, []byte) ([]byte, error) {
		time.Sleep(time.Millisecond)
		return []byte("{}"), nil
	})
	if _, u, err := Complete(t.Context(), c, send, "prompt", []byte("\x89PNG\r\n\x1a\n")); u != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(u, err)
	}
}

func TestChatProtocol(t *testing.T) {
	c := Config{Mode: Mock, Model: "demo", MaxTokens: 111, Timeout: time.Second}
	image := []byte("\x89PNG\r\n\x1a\n")
	calls := 0
	const response = `{"model":"demo","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{}"}}]}`
	send := exchange(func(_ context.Context, body []byte) ([]byte, error) {
		calls++
		var r request
		if err := json.Unmarshal(body, &r); err != nil {
			t.Fatal(err)
		}
		if r.Model != "demo" || r.Stream || r.MaxTokens != 111 || r.Temperature != 0 || r.Format["type"] != "json_object" || len(r.Messages) != 1 || r.Messages[0].Role != "user" {
			t.Fatal("wrong envelope")
		}
		parts := r.Messages[0].Content
		if len(parts) != 2 || parts[0].Type != "text" || parts[0].Text != "prompt" || parts[1].Type != "image_url" || parts[1].Image.URL != "data:image/png;base64,iVBORw0KGgo=" {
			t.Fatal("wrong image request")
		}
		return []byte(response), nil
	})
	if got, _, err := Complete(t.Context(), c, send, "prompt", image); err != nil || got != "{}" || calls != 1 {
		t.Fatal(got, err, calls)
	}
	if _, _, err := Complete(t.Context(), c, send, "prompt", []byte("text")); !errors.Is(err, ErrImage) || calls != 1 {
		t.Fatal(err)
	}
	partial := exchange(func(context.Context, []byte) ([]byte, error) {
		return []byte(strings.Replace(response, `"choices"`, `"usage":{"prompt_tokens":12,"image_units":1},"choices"`, 1)), nil
	})
	if _, usage, err := Complete(t.Context(), c, partial, "prompt", image); err != nil || usage != nil {
		t.Fatal("partial usage must stay unknown", err)
	}
	for _, raw := range []string{
		"invalid", strings.Repeat("x", maxReplyBytes+1),
		strings.Replace(response, "demo", "other", 1),
		strings.Replace(response, "stop", "length", 1),
		strings.Replace(response, "assistant", "user", 1),
		strings.Replace(response, `"content"`, `"refusal":"denied","content"`, 1),
		strings.Replace(response, `"choices"`, `"error":"SECRET","choices"`, 1),
	} {
		count := 0
		bad := exchange(func(context.Context, []byte) ([]byte, error) { count++; return []byte(raw), nil })
		_, _, err := Complete(t.Context(), c, bad, "prompt", image)
		if err == nil || count != 1 || strings.Contains(err.Error(), "SECRET") {
			t.Fatal(err, count)
		}
		if strings.Contains(raw, "length") && !errors.Is(err, ErrTruncated) {
			t.Fatal(err)
		}
	}
}
