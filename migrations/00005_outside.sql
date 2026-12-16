-- +goose Up
-- A charge the business closed as paid outside SALE: SALE does not verify it, so it is kept apart from SALE payments.
ALTER TABLE charges DROP CONSTRAINT charges_source_check;
ALTER TABLE charges ADD CONSTRAINT charges_source_check CHECK (source IN ('customer', 'team', 'cash', 'outside'));

-- +goose Down
UPDATE charges SET source = 'cash' WHERE source = 'outside';
ALTER TABLE charges DROP CONSTRAINT charges_source_check;
ALTER TABLE charges ADD CONSTRAINT charges_source_check CHECK (source IN ('customer', 'team', 'cash'));
