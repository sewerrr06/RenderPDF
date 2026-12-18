package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"renderpdf/internal/db"
	"renderpdf/internal/engine"
	"renderpdf/internal/middleware"
	"renderpdf/internal/queue"
)

type document struct {
	Slug    string          `json:"slug"`
	Engine  string          `json:"engine"`
	Content string          `json:"content"`
	Data    json.RawMessage `json:"data"`
	Webhook string          `json:"webhook_url"`
}

type job struct {
	queue.Task
	templateID *uuid.UUID
	version    *int32
}

func (a *App) public(s *gin.Engine) {
	g := s.Group("/v1", a.authenticate)
	g.POST("/templates/:slug/render", a.submit)
	g.POST("/render/:engine", a.submit)
	g.POST("/batch/render", a.submit)
	g.GET("/jobs/:id", a.poll)
}

func options(c *gin.Context, batch bool) (async, upload bool, err error) {
	async = batch
	if raw, ok := c.GetQuery("async"); ok {
		async, err = strconv.ParseBool(raw)
		if err != nil {
			return
		}
	}
	if raw, ok := c.GetQuery("sync"); ok {
		sync, e := strconv.ParseBool(raw)
		if _, has := c.GetQuery("async"); e != nil || has && async == sync {
			return false, false, errors.New("conflicting sync options")
		}
		async = !sync
	}
	out := c.Query("output")
	if batch && !async || async && out == "binary" || out != "" && out != "binary" && out != "url" {
		return false, false, errors.New("invalid output")
	}
	return async, async || out == "url", nil
}

func (a *App) submit(c *gin.Context) {
	ctx := c.Request.Context()
	w := c.MustGet("workspace").(uuid.UUID)
	batch := c.FullPath() == "/v1/batch/render"
	async, upload, err := options(c, batch)
	if err != nil {
		fail(c, 400, "invalid sync, async or output parameters")
		return
	}
	var docs []document
	if batch {
		var input struct {
			Documents []document `json:"documents"`
			Webhook   string     `json:"webhook_url"`
		}
		if !decode(c, &input, false) {
			return
		}
		docs = input.Documents
		if len(docs) == 0 || len(docs) > 100 {
			fail(c, 400, "provide 1 to 100 documents")
			return
		}
		for i := range docs {
			if docs[i].Webhook == "" {
				docs[i].Webhook = input.Webhook
			}
		}
	} else {
		var d document
		if !decode(c, &d, false) {
			return
		}
		d.Slug = c.Param("slug")
		d.Engine = c.Param("engine")
		docs = []document{d}
	}
	jobs := make([]job, len(docs))
	ids := make([]string, len(docs))
	tasks := make([]queue.Task, len(docs))
	total := 0
	for i, d := range docs {
		j := &jobs[i]
		if d.Slug != "" {
			t, e := a.db.BySlug(ctx, db.BySlugParams{WorkspaceID: w, Slug: d.Slug})
			if e != nil {
				result(c, nil, e)
				return
			}
			d.Engine, d.Content = t.Engine, t.Content
			j.templateID, j.version = &t.ID, &t.Version
		}
		total += len(d.Content) + len(d.Data) + len(d.Webhook)
		if total > engine.MaxPayloadSize {
			fail(c, 413, "expanded documents exceed 5 MiB")
			return
		}
		if engine.Validate(d.Engine, d.Content) != nil || queue.ValidateWebhook(d.Webhook) != nil || (!async && d.Webhook != "") {
			fail(c, 422, "invalid template or webhook")
			return
		}
		ids[i] = uuid.NewString()
		j.Task = queue.Task{ID: ids[i], Workspace: w.String(), Engine: d.Engine, Content: d.Content, Data: d.Data, Webhook: d.Webhook}
		tasks[i] = j.Task
	}
	if err = a.admit(ctx, w, jobs); err != nil {
		result(c, nil, err)
		return
	}
	if async {
		if err = a.queue.Enqueue(ctx, tasks); err != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _ = a.pool.Exec(cleanup, "UPDATE render_jobs SET status='failed',finished_at=now(),error_message='queue unavailable' WHERE id::text=ANY($1) AND status='queued'", ids)
			fail(c, 503, "queue unavailable")
			return
		}
		if batch {
			c.JSON(202, gin.H{"job_ids": ids})
		} else {
			c.JSON(202, gin.H{"job_id": ids[0]})
		}
		return
	}
	c.Header("X-Job-ID", ids[0])
	pdf, status, url, err := a.execute(ctx, tasks[0], upload)
	if err != nil {
		result(c, nil, err)
		return
	}
	if status == "failed" {
		fail(c, 422, "render failed")
		return
	}
	if upload {
		c.JSON(200, gin.H{"job_id": ids[0], "url": url})
		return
	}
	c.Data(200, "application/pdf", pdf)
}

func month(now time.Time) (time.Time, time.Time) {
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, 0)
}

// Charge once per accepted document, including failed renders. Retries by a
// worker never re-enter admission. The SQL guard survives Redis data loss.
func (a *App) admit(ctx context.Context, w uuid.UUID, jobs []job) error {
	start, end := month(time.Now())
	period := start.Format("2006-01")
	key := "quota:" + w.String() + ":" + period
	var limit, used int
	err := a.pool.QueryRow(ctx, `SELECT monthly_limit,COALESCE(m.used,0) FROM workspaces w LEFT JOIN monthly_usage m ON m.workspace_id=w.id AND m.period=$2 WHERE w.id=$1`, w, period).Scan(&limit, &used)
	if err != nil {
		return err
	}
	n := len(jobs)
	if err = middleware.Reserve(ctx, a.redis, key, used, n, limit, end.Add(time.Hour)); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			tidy, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			a.redis.Del(tidy, key)
		}
	}()
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	res, err := tx.Exec(ctx, `INSERT INTO monthly_usage(workspace_id,period,used)
 SELECT id,$2,$3::bigint FROM workspaces WHERE id=$1 AND monthly_limit >= $3::bigint
 ON CONFLICT(workspace_id,period) DO UPDATE SET used=monthly_usage.used+excluded.used
 WHERE monthly_usage.used+excluded.used <= (SELECT monthly_limit FROM workspaces WHERE id=$1)`, w, period, n)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return middleware.ErrLimit
	}
	rows := make([][]any, len(jobs))
	for i, j := range jobs {
		rows[i] = []any{uuid.MustParse(j.ID), w, j.templateID, j.version, j.Engine}
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"render_jobs"}, []string{"id", "workspace_id", "template_id", "template_version", "engine"}, pgx.CopyFromRows(rows))
	if err != nil {
		return err
	}
	err = tx.Commit(ctx)
	committed = err == nil
	return err
}

func (a *App) maintain(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		// Reconcile short-lived reservations with the committed ledger. SQL remains
		// the final arbiter even if Redis is reset while a request is in flight.
		start, end := month(time.Now())
		period := start.Format("2006-01")
		rows, e := a.pool.Query(ctx, "SELECT workspace_id::text,used FROM monthly_usage WHERE period=$1", period)
		if e == nil {
			for rows.Next() {
				var w string
				var n int
				if rows.Scan(&w, &n) == nil {
					a.redis.Set(ctx, "quota:"+w+":"+period, n, time.Until(end.Add(time.Hour)))
				}
			}
			rows.Close()
		}
		_, _ = a.pool.Exec(ctx, "UPDATE render_jobs SET status='failed',finished_at=now(),error_message='job expired' WHERE status='queued' AND created_at < now()-interval '24 hours'")
	}
}

func (a *App) process(ctx context.Context, t queue.Task) (string, string, error) {
	j, err := a.db.Job(ctx, db.JobParams{WorkspaceID: uuid.MustParse(t.Workspace), ID: uuid.MustParse(t.ID)})
	if err != nil {
		return "", "", err
	}
	if j.Status != "queued" {
		url, err := a.jobLink(ctx, j)
		return j.Status, url, err
	}
	_, status, url, err := a.execute(ctx, t, true)
	return status, url, err
}

func (a *App) execute(ctx context.Context, t queue.Task, upload bool) ([]byte, string, string, error) {
	start := time.Now()
	pdf, err := a.engine.Render(ctx, t.Engine, t.Content, t.Data)
	status := "completed"
	var key, message *string
	if err != nil {
		status = "failed"
		m := "render failed"
		message = &m
	}
	renders.WithLabelValues(t.Engine, status).Observe(time.Since(start).Seconds())
	if err == nil && upload {
		name := "pdf/" + t.Workspace + "/" + t.ID + ".pdf"
		put, cancel := context.WithTimeout(ctx, 12*time.Second)
		err = a.store.Put(put, name, pdf)
		cancel()
		if err != nil {
			status = "failed"
			m := "upload failed"
			message = &m
		} else {
			key = &name
		}
	}
	persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	var finished time.Time
	dbErr := a.pool.QueryRow(persist, `UPDATE render_jobs SET status=$3,duration_ms=$4,file_size_bytes=$5,storage_key=$6,error_message=$7,finished_at=now()
 WHERE workspace_id=$1 AND id=$2 AND status='queued' RETURNING finished_at`, t.Workspace, t.ID, status, time.Since(start).Milliseconds(), len(pdf), key, message).Scan(&finished)
	if dbErr != nil {
		return nil, "", "", dbErr
	}
	if key != nil {
		link, e := a.store.Link(persist, *key, finished)
		return nil, status, link, e
	}
	return pdf, status, "", nil
}

func (a *App) jobLink(ctx context.Context, j db.RenderJob) (string, error) {
	if !j.StorageKey.Valid || time.Since(j.FinishedAt.Time) >= 24*time.Hour {
		return "", nil
	}
	return a.store.Link(ctx, j.StorageKey.String, j.FinishedAt.Time)
}

func (a *App) poll(c *gin.Context) {
	ctx := c.Request.Context()
	w := c.MustGet("workspace").(uuid.UUID)
	j, err := a.db.Job(ctx, db.JobParams{WorkspaceID: w, ID: id(c)})
	if err != nil {
		result(c, nil, err)
		return
	}
	link, err := a.jobLink(ctx, j)
	out := gin.H{"job_id": j.ID, "status": j.Status, "engine": j.Engine, "duration_ms": j.DurationMs, "file_size_bytes": j.FileSizeBytes, "error_message": j.ErrorMessage}
	if link != "" {
		out["url"] = link
	} else if j.StorageKey.Valid {
		out["expired"] = true
	}
	result(c, out, err)
}
