-- +goose Up
ALTER TABLE appointments ADD COLUMN deposit_text text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE appointments DROP COLUMN deposit_text;
