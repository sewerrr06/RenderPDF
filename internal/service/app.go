package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"renderpdf/internal/config"
	"renderpdf/internal/dashboard"
	"renderpdf/internal/db"
	"renderpdf/internal/engine"
	"renderpdf/internal/queue"
	"renderpdf/internal/storage"
)

type App struct {
	cfg    config.Config
	pool   *pgxpool.Pool
	db     *db.Queries
	redis  *redis.Client
	store  *storage.Store
	engine *engine.Engine
	queue  *queue.Queue
	jwtKey []byte
}

var latency = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "renderpdf_http_seconds", Help: "Request duration by route.", Buckets: []float64{.01, .025, .05, .1, .25, .5, 1, 2, 5, 15, 30}}, []string{"route", "status"})
var renders = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "renderpdf_render_seconds", Help: "Render duration.", Buckets: []float64{.01, .025, .05, .1, .25, .5, 1, 2, 5, 15}}, []string{"engine", "status"})

func Run(worker bool) error {
	port := ":8080"
	if worker {
		port = ":8081"
	}
	if len(os.Args) > 1 && os.Args[1] == "health" {
		client := &http.Client{Timeout: 3 * time.Second}
		res, err := client.Get("http://127.0.0.1" + port + "/healthz")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New("not ready")
		}
		return nil
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.DB)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	options, err := redis.ParseURL(cfg.Redis)
	if err != nil {
		return errors.New("invalid Redis configuration")
	}
	r := redis.NewClient(options)
	defer r.Close()
	store, err := storage.New(cfg)
	if err != nil {
		return errors.New("invalid object store configuration")
	}
	jwtKey := sha256.Sum256([]byte("dashboard:" + cfg.Secret))
	a := &App{
		cfg: cfg, pool: pool, db: db.New(pool), redis: r, store: store,
		queue:  queue.New(r, cfg.Secret, cfg.WebhookSecret).WithOwner(db.AdminWorkspace.String()),
		engine: engine.New(cfg.Gotenberg, cfg.Concurrency), jwtKey: jwtKey[:],
	}
	if !worker {
		initCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		if err = db.Bootstrap(initCtx, pool, cfg.Monthly); err != nil {
			return fmt.Errorf("database bootstrap failed (%T)", err)
		}
		if cfg.InitBucket {
			for err = store.Bootstrap(initCtx); err != nil; err = store.Bootstrap(initCtx) {
				select {
				case <-initCtx.Done():
					return fmt.Errorf("bucket bootstrap failed (%T)", err)
				case <-time.After(time.Second):
				}
			}
		}
		go a.maintain(ctx)
	}
	srv := &http.Server{
		Addr: port, Handler: a.routes(worker), MaxHeaderBytes: 32768,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second,
	}
	errs := make(chan error, 2)
	go func() { errs <- srv.ListenAndServe() }()
	done := make(chan struct{})
	if worker {
		go func() { defer close(done); errs <- a.queue.Run(ctx, cfg.Concurrency, a.process) }()
	} else {
		close(done)
	}
	slog.Info("service started", "worker", worker)
	select {
	case <-ctx.Done():
	case err = <-errs:
		stop()
	}
	grace, cancel := context.WithTimeout(context.Background(), 38*time.Second)
	defer cancel()
	if e := srv.Shutdown(grace); e != nil {
		return e
	}
	select {
	case <-done:
	case <-grace.Done():
		return grace.Err()
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (a *App) routes(worker bool) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	s := gin.New()
	_ = s.SetTrustedProxies(nil)
	s.Use(func(c *gin.Context) {
		start := time.Now()
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'self'; frame-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; style-src 'self' 'unsafe-inline'")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, engine.MaxPayloadSize)
		defer func() {
			if recover() != nil {
				fail(c, 500, "internal error")
			}
			route := c.FullPath()
			code := c.Writer.Status()
			latency.WithLabelValues(route, fmt.Sprint(code)).Observe(time.Since(start).Seconds())
			if route != "/metrics" && route != "/healthz" {
				slog.Info("request", "route", route, "status", code, "duration_ms", time.Since(start).Milliseconds())
			}
		}()
		c.Next()
	})
	s.GET("/healthz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if a.pool.Ping(ctx) != nil || a.redis.Ping(ctx).Err() != nil || !a.store.Ready(ctx) {
			fail(c, 503, "dependencies unavailable")
			return
		}
		req, err := http.NewRequestWithContext(ctx, "GET", a.cfg.Gotenberg+"/health", nil)
		if err != nil {
			fail(c, 503, "html unavailable")
			return
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			fail(c, 503, "html unavailable")
			return
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			fail(c, 503, "html unavailable")
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	s.GET("/metrics", gin.WrapH(promhttp.Handler()))
	if !worker {
		a.management(s)
		a.public(s)
		assets := gin.WrapH(dashboard.Handler())
		for _, path := range []string{"/", "/app.js", "/builder.js", "/style.css", "/favicon.svg"} {
			s.GET(path, assets)
		}
	}
	return s
}
