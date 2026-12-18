-- name: Templates :many
SELECT * FROM templates WHERE workspace_id=$1 ORDER BY name;
-- name: BySlug :one
SELECT * FROM templates WHERE workspace_id=$1 AND slug=$2;
-- name: ByID :one
SELECT * FROM templates WHERE workspace_id=$1 AND id=$2;
-- name: CreateTemplate :one
INSERT INTO templates(workspace_id,slug,name,engine,content,sample_data) VALUES($1,$2,$3,$4,$5,$6) RETURNING *;
-- name: ChangeTemplate :one
UPDATE templates SET slug=$3,name=$4,engine=$5,content=$6,sample_data=$7,version=version+1,updated_at=now()
WHERE workspace_id=$1 AND id=$2 RETURNING *;
-- name: DeleteTemplate :execrows
DELETE FROM templates WHERE workspace_id=$1 AND id=$2;
-- name: Versions :many
SELECT v.* FROM template_versions v JOIN templates t ON v.template_id=t.id WHERE t.workspace_id=$1 AND t.id=$2 ORDER BY v.version DESC;
-- name: CreateKey :one
INSERT INTO api_keys(workspace_id,key_prefix,key_hash) VALUES ($1,$2,$3) RETURNING id;
-- name: RevokeKey :one
UPDATE api_keys SET is_active=false WHERE workspace_id=$1 AND id=$2 RETURNING key_hash;
-- name: Keys :many
SELECT id,key_prefix,is_active,last_used_at,created_at FROM api_keys WHERE workspace_id=$1 ORDER BY created_at DESC;
-- name: LookupKey :one
SELECT workspace_id FROM api_keys WHERE key_hash=$1 AND is_active;
-- name: Job :one
SELECT * FROM render_jobs WHERE workspace_id=$1 AND id=$2;
