-- +goose Up
CREATE TABLE workspaces (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), name text NOT NULL,
 plan text NOT NULL DEFAULT 'free' CHECK(plan IN ('free','starter','growth')),
 monthly_limit integer NOT NULL CHECK(monthly_limit>=0), stripe_customer_id text,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE api_keys (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL REFERENCES workspaces,
 key_prefix text NOT NULL, key_hash text NOT NULL UNIQUE, is_active boolean NOT NULL DEFAULT true,
 last_used_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE templates (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id uuid NOT NULL REFERENCES workspaces,
 slug text NOT NULL, name text NOT NULL, engine text NOT NULL CHECK(engine IN ('typst','html')),
 content text NOT NULL, sample_data jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), UNIQUE(workspace_id,slug)
);
CREATE TABLE template_versions (
 template_id uuid NOT NULL REFERENCES templates ON DELETE CASCADE, version integer NOT NULL,
 slug text NOT NULL, name text NOT NULL, engine text NOT NULL, content text NOT NULL,
 sample_data jsonb NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY(template_id,version)
);
-- +goose StatementBegin
CREATE FUNCTION save_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO template_versions VALUES(NEW.id,NEW.version,NEW.slug,NEW.name,NEW.engine,NEW.content,NEW.sample_data,NEW.updated_at);
 RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER save_version AFTER INSERT OR UPDATE ON templates FOR EACH ROW EXECUTE FUNCTION save_version();
CREATE TABLE render_jobs (
 id uuid PRIMARY KEY, workspace_id uuid NOT NULL REFERENCES workspaces,
 template_id uuid REFERENCES templates ON DELETE SET NULL, template_version integer,
 status text NOT NULL DEFAULT 'queued' CHECK(status IN ('queued','completed','failed')),
 engine text NOT NULL CHECK(engine IN ('typst','html')), duration_ms integer,
 file_size_bytes bigint, storage_key text, error_message text, created_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz
);
CREATE INDEX jobs_usage ON render_jobs(workspace_id,created_at,status);
CREATE INDEX jobs_pending ON render_jobs(created_at) WHERE status='queued';
CREATE TABLE monthly_usage (
 workspace_id uuid NOT NULL REFERENCES workspaces, period text NOT NULL,
 used bigint NOT NULL DEFAULT 0, PRIMARY KEY(workspace_id,period)
);
-- +goose Down
DROP TABLE monthly_usage,render_jobs,template_versions,templates,api_keys,workspaces;
DROP FUNCTION save_version();
