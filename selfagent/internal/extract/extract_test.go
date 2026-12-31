package extract

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReadOCR(t *testing.T) {
	ocr, err := NewOCR("http://127.0.0.1:3000")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "sample" || r.Method != "POST" || r.URL.Path != "/extract" || r.Header.Get("Content-Type") != "application/octet-stream" {
			t.Error("wrong OCR request")
		}
		io.WriteString(w, `{
		  "version":"rapidocr-test","scope":"single_cny_sale",
		  "lines":[{"text":"实付：138.00","box":[0,1,80,20],"quad":[[0,1],[80,1],[80,21],[0,21]],"confidence":0.97}],
		  "fields":{"paid":{"raw":"138.00","label":"实付","page":1,"box":[0,1,80,20],"confidence":0.97,"line_index":0,"label_line_index":0}}
		}`)
	}))
	defer server.Close()
	ocr.endpoint = server.URL + "/extract"
	out := ocr.Read(t.Context(), []byte("sample"))
	if out.Error != "" || len(out.Lines) != 1 {
		t.Fatal(out)
	}
	line := out.Lines[0]
	if line.Text != "实付：138.00" || line.Quad[2] != [2]int{80, 21} || line.Confidence == nil || *line.Confidence != 0.97 {
		t.Fatal(line)
	}
	e := out.Fields["paid"]
	if e.LineIndex == nil || *e.LineIndex != 0 || e.LabelLineIndex == nil || *e.LabelLineIndex != 0 {
		t.Fatal(e)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if got := ocr.Read(ctx, nil).Error; got != "ocr_timeout" {
		t.Fatal(got)
	}
}

func TestOCRFailures(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{400, "", "ocr_invalid_image"},
		{503, "", "ocr_unavailable"},
		{504, "", "ocr_timeout"},
		{500, "", "ocr_http_error"},
		{200, "not JSON", "ocr_invalid_response"},
		{200, `{"version":"rapidocr-test","lines":[]}`, "ocr_no_text"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			ocr := OCR{endpoint: server.URL, client: server.Client()}
			if got := ocr.Read(t.Context(), nil).Error; got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
