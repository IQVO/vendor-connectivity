-- When a cancel request reached an acknowledged purchase order and was refused (ADR 0017).
-- NULL until then; the state does not change.
ALTER TABLE purchase_orders
    ADD COLUMN cancel_refused_at TIMESTAMPTZ;
