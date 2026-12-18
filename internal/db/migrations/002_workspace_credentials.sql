-- +goose Up
-- Provisioned workspaces receive a random 256-bit dashboard credential once.
ALTER TABLE workspaces ADD COLUMN dashboard_hash text;
-- +goose Down
ALTER TABLE workspaces DROP COLUMN dashboard_hash;
