-- +goose Up
ALTER TABLE charges ADD COLUMN extra boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE charges DROP COLUMN extra;
