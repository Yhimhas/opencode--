// Package extract isolates transport and model-specific response formats.
package extract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"selfagent/internal/receipt"
)

type Reader interface {
	Read(context.Context, []byte) receipt.Extraction
}

func Digest(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

type OCR struct {
	endpoint string
	client   *http.Client
}

func NewOCR(endpoint string) (*OCR, error) {
	switch endpoint {
	case "http://ocr:3000", "http://127.0.0.1:3000":
	default:
		return nil, fmt.Errorf("OCR_URL must point to the bundled local service")
	}
	return &OCR{endpoint: endpoint + "/extract", client: &http.Client{
		Timeout: 15 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func ocrTransportError(err error) receipt.Extraction {
	if errors.Is(err, context.DeadlineExceeded) {
		return receipt.Extraction{Error: "ocr_timeout"}
	}
	return receipt.Extraction{Error: "ocr_unavailable"}
}

func (o *OCR) Read(ctx context.Context, data []byte) receipt.Extraction {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint, bytes.NewReader(data))
	if err != nil {
		return receipt.Extraction{Error: "ocr_request"}
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := o.client.Do(req)
	if err != nil {
		return ocrTransportError(err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusGatewayTimeout, http.StatusRequestTimeout:
		return receipt.Extraction{Error: "ocr_timeout"}
	case http.StatusServiceUnavailable, http.StatusTooManyRequests:
		return receipt.Extraction{Error: "ocr_unavailable"}
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		return receipt.Extraction{Error: "ocr_invalid_image"}
	default:
		return receipt.Extraction{Error: "ocr_http_error"}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil {
		return ocrTransportError(err)
	}
	var out receipt.Extraction
	if len(body) > 1<<20 || json.Unmarshal(body, &out) != nil || out.Version == "" {
		return receipt.Extraction{Error: "ocr_invalid_response"}
	}
	if strings.HasPrefix(out.Version, "rapidocr-") && len(out.Lines) == 0 && out.Error == "" {
		out.Error = "ocr_no_text"
	}
	return out
}

// FixtureVLM never contacts a provider. Unregistered images have no predictions.
type FixtureVLM struct{}

func (FixtureVLM) Read(_ context.Context, data []byte) receipt.Extraction {
	out := receipt.Extraction{Version: "fixture-vlm-v1", Scope: "unknown"}
	var number string
	switch Digest(data) {
	case "c843c9661f8e379fba8cad0e85b3cd15305e0fc12e104dc4b30fc0280e95396f":
		number = "000123"
	case "eb756362fcdb1c7d3003f3c779ba24cad644560b99e68e3f639da1defd49b967":
		number = "000124"
	default:
		out.Error = "no_fixture"
		return out
	}
	out.Scope = "single_cny_sale"
	out.Fields = map[string]receipt.Evidence{
		"date":   {Raw: "2026-12-20", Label: "交易日期", Page: 1, Box: [4]int{300, 80, 150, 36}},
		"number": {Raw: number, Label: "小票号", Page: 1, Box: [4]int{300, 128, 100, 36}},
		"paid":   {Raw: "138.00", Label: "实付", Page: 1, Box: [4]int{300, 272, 100, 36}},
	}
	if number == "000124" {
		out.Fields["paid"] = receipt.Evidence{Raw: "188.00", Label: "小计", Page: 1, Box: [4]int{300, 176, 100, 36}}
	}
	return out
}
