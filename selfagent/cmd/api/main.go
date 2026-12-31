package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"selfagent/internal/extract"
	"selfagent/internal/httpapi"
	"selfagent/internal/provider"
	"selfagent/internal/store"
	"selfagent/internal/workflow"
)

func main() {
	token := os.Getenv("API_TOKEN")
	if len(token) < 16 || strings.ContainsAny(token, " \r\n\t") || strings.HasPrefix(token, "replace-") {
		log.Fatal("set API_TOKEN to at least 16 non-whitespace characters")
	}
	retention, err := time.ParseDuration(os.Getenv("IMAGE_RETENTION"))
	if err != nil || retention <= 0 {
		log.Fatal("set a positive IMAGE_RETENTION, e.g. 24h")
	}
	ocr, err := extract.NewOCR(os.Getenv("OCR_URL"))
	if err != nil {
		log.Fatal(err)
	}
	if os.Getenv("ENABLE_CORRECTION") != "false" || os.Getenv("ALLOW_CLOUD") != "false" || os.Getenv("MODEL_BUDGET_CENTS") != "0" {
		log.Fatal("local mode requires ENABLE_CORRECTION=false, ALLOW_CLOUD=false and MODEL_BUDGET_CENTS=0")
	}
	vlmConfig, err := provider.Load(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}
	vlm, err := extract.NewVLM(vlmConfig)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var db store.Store
	addr := "127.0.0.1:8080"
	switch os.Getenv("STORE") {
	case "memory":
		db = store.NewMemory()
		log.Print("memory mode: job history is ephemeral")
	case "postgres":
		dsn := os.Getenv("DATABASE_URL")
		if dsn == "" {
			log.Fatal("DATABASE_URL is required")
		}
		pg, err := store.Open(ctx, dsn)
		if err != nil {
			log.Fatal("PostgreSQL connection or schema initialization failed")
		}
		defer pg.Close()
		db = pg
		if os.Getenv("CONTAINER_BIND") == "true" {
			addr = ":8080"
		}
	default:
		log.Fatal("set STORE to postgres or memory")
	}
	worker, err := workflow.New(ctx, db, ocr, vlm)
	if err != nil {
		log.Fatal(err)
	}
	gin.SetMode(gin.ReleaseMode)
	srv := &http.Server{
		Addr: addr, Handler: httpapi.New(db, token, retention, vlmConfig),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second,
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		worker.Run(ctx)
	}()
	shutdown := make(chan struct{})
	go func() {
		defer close(shutdown)
		<-ctx.Done()
		stop, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = srv.Shutdown(stop)
	}()
	log.Printf("listening on %s, local OCR and offline VLM (%s)", addr, vlmConfig.Mode)
	if err = srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-shutdown
	<-stopped
}
