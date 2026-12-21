package service

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	qrcode "github.com/skip2/go-qrcode"
	"renderpdf/internal/db"
	"renderpdf/internal/engine"
	"renderpdf/internal/middleware"
)

func fail(c *gin.Context, code int, msg string) { c.AbortWithStatusJSON(code, gin.H{"error": msg}) }

func result(c *gin.Context, v any, err error) {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		c.JSON(200, v)
	case errors.Is(err, pgx.ErrNoRows):
		fail(c, 404, "not found")
	case errors.As(err, &pg) && pg.Code == "23505":
		fail(c, 409, "already exists")
	case errors.Is(err, middleware.ErrLimit):
		fail(c, 429, "rate or monthly limit reached")
	default:
		fail(c, 503, "service unavailable")
	}
}

func decode(c *gin.Context, dst any, optional bool) bool {
	raw, err := io.ReadAll(c.Request.Body)
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		fail(c, 413, "maximum request size is 5 MiB")
		return false
	}
	if err == nil && optional && len(raw) == 0 {
		return true
	}
	if err != nil || strings.TrimSpace(string(raw)) == "null" || json.Unmarshal(raw, dst) != nil {
		fail(c, 400, "invalid JSON")
		return false
	}
	return true
}

func digest(s string) string { d := sha256.Sum256([]byte(s)); return hex.EncodeToString(d[:]) }

func id(c *gin.Context) uuid.UUID { v, _ := uuid.Parse(c.Param("id")); return v }

func (a *App) login(c *gin.Context) {
	if err := middleware.Rate(c.Request.Context(), a.redis, "login:"+c.ClientIP(), 15); err != nil {
		result(c, nil, err)
		return
	}
	var in struct {
		Password  string
		Workspace string `json:"workspace_id"`
	}
	if !decode(c, &in, false) {
		return
	}
	w := db.AdminWorkspace
	expected := digest(a.cfg.Password)
	if in.Workspace != "" {
		var err error
		w, err = uuid.Parse(in.Workspace)
		if err != nil {
			fail(c, 401, "invalid credentials")
			return
		}
		if w != db.AdminWorkspace {
			if err = a.pool.QueryRow(c.Request.Context(), "SELECT dashboard_hash FROM workspaces WHERE id=$1 AND dashboard_hash IS NOT NULL", w).Scan(&expected); err != nil {
				fail(c, 401, "invalid credentials")
				return
			}
		}
	}
	if subtle.ConstantTimeCompare([]byte(digest(in.Password)), []byte(expected)) != 1 {
		fail(c, 401, "invalid password")
		return
	}
	claims := jwt.RegisteredClaims{Subject: w.String(), Issuer: "renderpdf", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.jwtKey)
	result(c, gin.H{"token": token}, err)
}

func (a *App) admin(c *gin.Context) {
	raw, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok {
		fail(c, 401, "sign in required")
		return
	}
	claims := new(jwt.RegisteredClaims)
	token, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return a.jwtKey, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("renderpdf"), jwt.WithExpirationRequired())
	w, parseErr := uuid.Parse(claims.Subject)
	if err != nil || !token.Valid || parseErr != nil || w == uuid.Nil {
		fail(c, 401, "invalid session")
		return
	}
	c.Set("workspace", w)
	c.Next()
}

func workspace(c *gin.Context) uuid.UUID { return c.MustGet("workspace").(uuid.UUID) }

func (a *App) provision(c *gin.Context) {
	if workspace(c) != db.AdminWorkspace {
		fail(c, 403, "owner access required")
		return
	}
	var in struct {
		Name  string
		Limit int `json:"monthly_limit"`
	}
	if !decode(c, &in, false) {
		return
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 200 || in.Limit < 1 || in.Limit > 2147483647 {
		fail(c, 422, "invalid workspace name or limit")
		return
	}
	ctx := c.Request.Context()
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		result(c, nil, err)
		return
	}
	defer tx.Rollback(ctx)
	w := uuid.New()
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		fail(c, 500, "cannot create workspace")
		return
	}
	password := base64.RawURLEncoding.EncodeToString(b)
	_, err = tx.Exec(ctx, "INSERT INTO workspaces(id,name,monthly_limit,dashboard_hash) VALUES($1,$2,$3,$4)", w, in.Name, in.Limit, digest(password))
	if err == nil {
		err = db.Seed(ctx, tx, w)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	result(c, gin.H{"workspace_id": w, "password": password, "webhook_secret": a.queue.SigningKey(w.String())}, err)
}

func (a *App) management(s *gin.Engine) {
	s.POST("/api/v1/login", a.login)
	g := s.Group("/api/v1", a.admin)
	g.POST("/workspaces", a.provision)
	g.GET("/templates", func(c *gin.Context) { v, e := a.db.Templates(c.Request.Context(), workspace(c)); result(c, v, e) })
	g.GET("/templates/:id", func(c *gin.Context) {
		v, e := a.db.ByID(c.Request.Context(), db.ByIDParams{WorkspaceID: workspace(c), ID: id(c)})
		result(c, v, e)
	})
	g.GET("/templates/:id/versions", func(c *gin.Context) {
		v, e := a.db.Versions(c.Request.Context(), db.VersionsParams{WorkspaceID: workspace(c), ID: id(c)})
		result(c, v, e)
	})
	g.POST("/templates", a.save)
	g.PUT("/templates/:id", a.save)
	g.DELETE("/templates/:id", func(c *gin.Context) {
		n, e := a.db.DeleteTemplate(c.Request.Context(), db.DeleteTemplateParams{WorkspaceID: workspace(c), ID: id(c)})
		if n == 0 && e == nil {
			e = pgx.ErrNoRows
		}
		result(c, gin.H{"deleted": n}, e)
	})
	g.POST("/templates/:id/preview", a.preview)
	g.GET("/keys", func(c *gin.Context) { v, e := a.db.Keys(c.Request.Context(), workspace(c)); result(c, v, e) })
	g.POST("/keys", func(c *gin.Context) {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			fail(c, 500, "cannot generate key")
			return
		}
		raw := "rp_" + base64.RawURLEncoding.EncodeToString(b)
		key, e := a.db.CreateKey(c.Request.Context(), db.CreateKeyParams{WorkspaceID: workspace(c), KeyPrefix: raw[:11], KeyHash: digest(raw)})
		result(c, gin.H{"id": key, "key": raw}, e)
	})
	g.DELETE("/keys/:id", func(c *gin.Context) {
		ctx := c.Request.Context()
		hash, e := a.db.RevokeKey(ctx, db.RevokeKeyParams{WorkspaceID: workspace(c), ID: id(c)})
		if e == nil {
			e = a.redis.Set(ctx, "key:"+hash, "revoked", time.Minute).Err()
		}
		result(c, gin.H{"revoked": true}, e)
	})
	g.GET("/usage", a.usage)
	g.GET("/jobs", a.managementJobs)
	g.POST("/qr-preview", func(c *gin.Context) {
		var in struct {
			Text string `json:"text"`
		}
		if !decode(c, &in, false) {
			return
		}
		if len(in.Text) == 0 || len(in.Text) > 2048 {
			fail(c, 400, "invalid QR text")
			return
		}
		img, err := qrcode.Encode(in.Text, qrcode.Medium, 128)
		if err != nil {
			fail(c, 400, "invalid QR text")
			return
		}
		c.Data(200, "image/png", img)
	})
}

var slugPattern = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,79}$")

func (a *App) save(c *gin.Context) {
	var in db.CreateTemplateParams
	if !decode(c, &in, false) {
		return
	}
	in.WorkspaceID = workspace(c)
	if len(in.SampleData) == 0 {
		in.SampleData = json.RawMessage("{}")
	}
	if !slugPattern.MatchString(in.Slug) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 240 || engine.Validate(in.Engine, in.Content) != nil {
		fail(c, 422, "invalid slug, name or template")
		return
	}
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodPost {
		v, e := a.db.CreateTemplate(ctx, in)
		result(c, v, e)
		return
	}
	v, e := a.db.ChangeTemplate(ctx, db.ChangeTemplateParams{ID: id(c), WorkspaceID: in.WorkspaceID, Slug: in.Slug, Name: in.Name, Engine: in.Engine, Content: in.Content, SampleData: in.SampleData})
	result(c, v, e)
}

func (a *App) preview(c *gin.Context) {
	ctx := c.Request.Context()
	if err := middleware.Rate(ctx, a.redis, "preview:"+workspace(c).String(), 60); err != nil {
		result(c, nil, err)
		return
	}
	v, e := a.db.ByID(ctx, db.ByIDParams{WorkspaceID: workspace(c), ID: id(c)})
	if e != nil {
		result(c, nil, e)
		return
	}
	if !decode(c, &v, true) {
		return
	}
	pdf, e := a.engine.Render(ctx, v.Engine, v.Content, v.SampleData)
	if e != nil {
		fail(c, 422, "preview failed, check template and sample data")
		return
	}
	c.Data(200, "application/pdf", pdf)
}

func (a *App) usage(c *gin.Context) {
	var used, limit, failed, completed, queued int
	start, _ := month(time.Now())
	err := a.pool.QueryRow(c.Request.Context(), `SELECT COALESCE(m.used,0),w.monthly_limit,
 count(j.id) FILTER(WHERE j.status='failed'),count(j.id) FILTER(WHERE j.status='completed'),
 count(j.id) FILTER(WHERE j.status='queued')
 FROM workspaces w LEFT JOIN monthly_usage m ON w.id=m.workspace_id AND m.period=$2
 LEFT JOIN render_jobs j ON w.id=j.workspace_id AND j.created_at >= $3
 WHERE w.id=$1 GROUP BY w.id,m.used`, workspace(c), start.Format("2006-01"), start).Scan(&used, &limit, &failed, &completed, &queued)
	result(c, gin.H{"used": used, "monthly_limit": limit, "completed": completed, "failed": failed, "queued": queued, "error_rate": float64(failed) / float64(max(1, failed+completed))}, err)
}

func (a *App) authenticate(c *gin.Context) {
	raw := c.GetHeader("X-API-Key")
	if !strings.HasPrefix(raw, "rp_") || len(raw) != 46 {
		fail(c, 401, "invalid API key")
		return
	}
	ctx := c.Request.Context()
	hash := digest(raw)
	k := "key:" + hash
	cached, err := a.redis.Get(ctx, k).Result()
	if errors.Is(err, redis.Nil) {
		w, e := a.db.LookupKey(ctx, hash)
		if errors.Is(e, pgx.ErrNoRows) {
			fail(c, 401, "invalid API key")
			return
		}
		if e != nil {
			result(c, nil, e)
			return
		}
		cached = w.String()
		ok, e := a.redis.SetNX(ctx, k, cached, 30*time.Second).Result()
		err = e
		if !ok && e == nil {
			cached, err = a.redis.Get(ctx, k).Result()
		}
	}
	if err != nil {
		result(c, nil, err)
		return
	}
	w, err := uuid.Parse(cached)
	if err != nil {
		fail(c, 401, "invalid API key")
		return
	}
	if err = middleware.Rate(ctx, a.redis, w.String(), a.cfg.Rate); err != nil {
		result(c, nil, err)
		return
	}
	if ok, _ := a.redis.SetNX(ctx, "seen:"+hash, 1, time.Minute).Result(); ok {
		_, _ = a.pool.Exec(ctx, "UPDATE api_keys SET last_used_at=now() WHERE key_hash=$1", hash)
	}
	c.Set("workspace", w)
	c.Next()
}

// managementJobs returns only workspace-scoped render metadata; payloads are never returned.
func (a *App) managementJobs(c *gin.Context) {
	rows, err := a.pool.Query(c.Request.Context(), `SELECT j.id::text, COALESCE(t.name, 'Direct / deleted'), j.engine, j.status, j.duration_ms, j.file_size_bytes, j.created_at FROM render_jobs j LEFT JOIN templates t ON t.id=j.template_id AND t.workspace_id=j.workspace_id WHERE j.workspace_id=$1 ORDER BY j.created_at DESC LIMIT 200`, workspace(c))
	if err != nil {
		result(c, nil, err)
		return
	}
	defer rows.Close()
	jobs := make([]gin.H, 0)
	for rows.Next() {
		var id, name, engine, status string
		var duration *int
		var size *int64
		var created time.Time
		if err = rows.Scan(&id, &name, &engine, &status, &duration, &size, &created); err != nil {
			result(c, nil, err)
			return
		}
		jobs = append(jobs, gin.H{"id": id, "template": name, "engine": engine, "status": status, "duration_ms": duration, "size": size, "created_at": created})
	}
	if err = rows.Err(); err != nil {
		result(c, nil, err)
		return
	}
	result(c, jobs, nil)
}
