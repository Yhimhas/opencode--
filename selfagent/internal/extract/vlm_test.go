package extract

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"selfagent/internal/provider"
	"selfagent/internal/receipt"
)

func TestMockMatchesFixture(t *testing.T) {
	if _, err := NewVLM(provider.Config{Mode: "cloud"}); err == nil {
		t.Fatal("cloud enabled")
	}
	reader, err := NewVLM(provider.Config{Mode: provider.Mock, Model: "demo", Timeout: time.Second, MaxTokens: 512})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"normal.png", "conflict.png", "ocr/reordered.jpg"} {
		data, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		want := (FixtureVLM{}).Read(t.Context(), data)
		got := reader.Read(t.Context(), data)
		want.Version = "mock-chat-v1/glm/demo"
		if !reflect.DeepEqual(want, got) {
			t.Error(name, got)
		}
	}
}

func TestVLMRejectsUnsafeResults(t *testing.T) {
	data, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	ocr := (FixtureVLM{}).Read(t.Context(), data)
	r := chatReader{config: provider.Config{Mode: provider.Mock, Model: "demo", Timeout: time.Second, MaxTokens: 512}}
	check := func(ctx context.Context, code string) receipt.Assessment {
		t.Helper()
		x := r.Read(ctx, data)
		if x.Error != code {
			t.Fatalf("got %q want %q", x.Error, code)
		}
		j := receipt.Job{State: receipt.State{Width: 600, Height: 400, OCR: &ocr, VLM: &x}}
		j.Decide()
		if j.Status != receipt.Waiting || j.State.Result != nil {
			t.Fatal("automatic release")
		}
		return *j.State.Assessment
	}
	for _, raw := range []string{
		`{"scope":"single_cny_sale","fields":{},"approved":true}`,
		`{"scope":"single_cny_sale","fields":{"bogus":{}}}`,
		`{"scope":"single_cny_sale","fields":{}}{}`,
		`{"scope":"unknown","fields":{"paid":{"raw":"12","label":"实付","page":1,"box":[1,2,3]}}}`,
	} {
		r.transport = provider.MockTransport{Respond: func(context.Context, []byte) (string, error) { return raw, nil }}
		check(t.Context(), "vlm_invalid_response")
	}
	r.transport = provider.MockTransport{Respond: func(ctx context.Context, b []byte) (string, error) {
		raw, err := fixtureReply(ctx, b)
		return strings.Replace(raw, `"box":[300,272,100,36]`, `"box":null`, 1), err
	}}
	if a := check(t.Context(), ""); !slices.Contains(a.Reasons, "paid.invalid_location") {
		t.Error(a)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	check(ctx, "vlm_cancelled")
	r.transport = provider.MockTransport{Respond: func(context.Context, []byte) (string, error) { return "", errors.New("SECRET") }}
	check(t.Context(), "vlm_unavailable")
	r.config.Timeout = 5 * time.Millisecond
	r.transport = provider.MockTransport{Respond: func(ctx context.Context, _ []byte) (string, error) { <-ctx.Done(); return "", ctx.Err() }}
	check(t.Context(), "vlm_timeout")
}
