package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
	"selfagent/internal/workflow"
)

func TestMockAccountingAPI(t *testing.T) {
	cfg, err := provider.Load(func(k string) string {
		switch k {
		case "VLM_MODE":
			return "mock"
		case "VLM_TIMEOUT":
			return "50ms"
		case "MOCK_RESPONSE_DELAY":
			return "500ms"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	db := store.NewMemory()
	h := New(db, "test", time.Hour, cfg)
	data, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body []byte, token string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if path == "/jobs" {
			req.Header.Set("Content-Type", "image/png")
			req.Header.Set("Idempotency-Key", "submit-1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d", path, status, w.Code)
		}
		return w.Body.Bytes()
	}
	var j receipt.Job
	if err := json.Unmarshal(post("/jobs", data, "test", 202), &j); err != nil {
		t.Fatal(err)
	}
	if j.State.Billing == nil || j.State.Billing.Status != billing.Ready {
		t.Fatal(j)
	}
	v, err := extract.NewVLM(cfg)
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflow.New(t.Context(), db, extract.FixtureVLM{}, v)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(post("/jobs", data, "test", 202), &j); err != nil {
		t.Fatal(err)
	}
	l := j.State.Billing
	if j.Status != receipt.Waiting || l.Status != billing.Unknown || l.Reason != "vlm_timeout" || l.Held != l.ReservedCents || l.Held == 0 || l.Calls != 1 || l.Charged != 0 {
		t.Fatal(j.Status, l)
	}
	if result, err := json.Marshal(j.State.VLM); err != nil || extract.Digest(result) != l.ResultDigest {
		t.Fatal("billing digest differs from stored evidence")
	}
	path := "/jobs/" + j.ID + "/mock-reconcile"
	body := []byte(`{"call_id":"` + l.CallID + `","outcome":"no_charge"}`)
	post(path, body, "bad", 401)
	post(path, []byte(`{"call_id":"different","outcome":"no_charge"}`), "test", 409)
	post(path, []byte(`{"call_id":"`+l.CallID+`","outcome":"charged","completion_tokens":100000}`), "test", 422)
	post(path, []byte(`{"call_id":"`+l.CallID+`","outcome":"no_charge","amount":0}`), "test", 400)
	a := post(path, body, "test", 200)
	if !bytes.Equal(a, post(path, body, "test", 200)) || strings.Contains(string(a), "000123") || strings.Contains(string(a), "fields") {
		t.Fatal("unsafe duplicate confirmation")
	}
	after, err := db.Get(t.Context(), j.ID)
	if err != nil || after.Version != j.Version+1 || after.Status != receipt.Waiting || after.State.Billing.Available != l.Budget || after.State.Billing.Calls != 1 {
		t.Fatal(err, after)
	}
}
