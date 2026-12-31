package httpapi

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

type api struct {
	db        store.Store
	retention time.Duration
	vlm       provider.Config
}

func New(db store.Store, token string, retention time.Duration, vlm provider.Config) http.Handler {
	a := api{db: db, retention: retention, vlm: vlm}
	r := gin.New()
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(200, gin.H{"ok": true, "mode": "fixed-d", "ocr": "local", "vlm": vlm.Mode, "vlm_offline": true})
	})
	jobs := r.Group("/jobs", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if token == "" || subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), []byte("Bearer "+token)) != 1 {
			c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
			return
		}
		if id := c.Param("id"); id != "" {
			if _, err := uuid.Parse(id); err != nil {
				c.AbortWithStatusJSON(404, gin.H{"error": "not_found"})
				return
			}
		}
	})
	jobs.POST("", a.submit)
	jobs.GET("/:id", a.get)
	jobs.GET("/:id/image", a.image)
	jobs.POST("/:id/review", a.review)
	jobs.POST("/:id/mock-reconcile", a.reconcile)
	jobs.GET("/:id/events", a.events)
	return r
}

func fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		c.JSON(404, gin.H{"error": "not_found"})
	case errors.Is(err, receipt.ErrConflict):
		c.JSON(409, gin.H{"error": "conflict"})
	case errors.Is(err, receipt.ErrReview):
		c.JSON(422, gin.H{"error": "invalid_review"})
	case errors.Is(err, billing.ErrInvalid):
		c.JSON(422, gin.H{"error": "invalid_mock_resolution"})
	default:
		c.JSON(503, gin.H{"error": "storage_unavailable"})
	}
}

func (a api) submit(c *gin.Context) {
	key := strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	if key == "" || len(key) > 128 {
		c.JSON(400, gin.H{"error": "invalid_idempotency_key"})
		return
	}
	const maxSize = 5 << 20
	data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxSize))
	if err != nil {
		c.JSON(413, gin.H{"error": "invalid_body_or_too_large"})
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") || c.ContentType() != "image/"+format {
		c.JSON(415, gin.H{"error": "expected_png_or_jpeg"})
		return
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 12000000/cfg.Height {
		c.JSON(413, gin.H{"error": "invalid_dimensions"})
		return
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		c.JSON(400, gin.H{"error": "corrupt_image"})
		return
	}
	in := store.Input{
		Job: receipt.Job{ID: uuid.NewString(), Version: 1, Status: receipt.Pending, State: receipt.State{Rules: receipt.RulesVersion, Width: cfg.Width, Height: cfg.Height}},
		Key: key, Digest: extract.Digest(data), Image: data, Expires: time.Now().Add(a.retention),
	}
	if a.vlm.Mode == provider.Mock {
		in.Job.State.Billing = billing.New(a.vlm.Plan, time.Now().UTC())
	}
	job, err := a.db.Create(c.Request.Context(), in)
	if err != nil {
		fail(c, err)
		return
	}
	c.Header("Location", "/jobs/"+job.ID)
	c.JSON(202, job)
}

func (a api) reconcile(c *gin.Context) {
	var input billing.Resolution
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1024))
	d.DisallowUnknownFields()
	if c.ContentType() != "application/json" || d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || input.CallID == "" {
		c.JSON(400, gin.H{"error": "invalid_mock_resolution"})
		return
	}
	j, err := store.Reconcile(c.Request.Context(), a.db, c.Param("id"), input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"version": j.Version, "mock_billing": j.State.Billing})
}

func (a api) get(c *gin.Context) {
	job, err := a.db.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, job)
}

func (a api) image(c *gin.Context) {
	data, err := a.db.Image(c.Request.Context(), c.Param("id"))
	if err != nil {
		fail(c, err)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(200, http.DetectContentType(data), data)
}

func (a api) review(c *gin.Context) {
	ctx := c.Request.Context()
	var input receipt.Review
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
	d.DisallowUnknownFields()
	if c.ContentType() != "application/json" || d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		c.JSON(400, gin.H{"error": "invalid_json"})
		return
	}
	job, err := a.db.Get(ctx, c.Param("id"))
	if err == nil {
		err = job.Apply(input)
	}
	if err == nil {
		err = a.db.Save(ctx, &job)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, job)
}

// SSE is a view of committed snapshots. Reconnect with GET /jobs/:id for full state.
func (a api) events(c *gin.Context) {
	ctx := c.Request.Context()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var last int64
	for {
		job, err := a.db.Get(ctx, c.Param("id"))
		if err != nil {
			if last == 0 {
				fail(c, err)
			}
			return
		}
		if last == 0 {
			c.Header("Content-Type", "text/event-stream")
			c.Header("X-Accel-Buffering", "no")
		}
		if last != job.Version {
			_, err = fmt.Fprintf(c.Writer, "id: %d\nevent: status\ndata: {\"id\":%q,\"status\":%q,\"version\":%d}\n\n", job.Version, job.ID, job.Status, job.Version)
			if err != nil {
				return
			}
			c.Writer.Flush()
			last = job.Version
		}
		if job.Status == receipt.Completed || job.Status == receipt.Rejected {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
