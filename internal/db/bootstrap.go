package db

import (
	"context"
	"embed"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"renderpdf/starters"
)

//go:embed migrations/*.sql
var migrations embed.FS
var AdminWorkspace = uuid.MustParse("b5d02c6a-72de-4c7f-9921-ee7e5602ea49")

func Bootstrap(ctx context.Context, pool *pgxpool.Pool, limit int) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock(857243)"); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), "SELECT pg_advisory_unlock(857243)")
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	goose.SetBaseFS(migrations)
	goose.SetLogger(goose.NopLogger())
	if err = goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err = goose.UpContext(ctx, sqlDB, "migrations"); err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	res, err := tx.Exec(ctx, "INSERT INTO workspaces(id,name,monthly_limit) VALUES($1,'RenderPDF',$2) ON CONFLICT DO NOTHING", AdminWorkspace, limit)
	if err != nil {
		return err
	}
	if res.RowsAffected() > 0 {
		if err = Seed(ctx, tx, AdminWorkspace); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func Seed(ctx context.Context, tx pgx.Tx, workspace uuid.UUID) error {
	for _, t := range starters.All() {
		_, err := New(tx).CreateTemplate(ctx, CreateTemplateParams{WorkspaceID: workspace, Slug: t.Slug, Name: t.Name, Engine: t.Engine, Content: t.Content, SampleData: t.SampleData})
		if err != nil {
			return err
		}
	}
	return nil
}
