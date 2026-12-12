-- The cancel refusal of a purchase order (ADR 0017), reversed.

ALTER TABLE purchase_orders
    DROP COLUMN IF EXISTS cancel_refused_at;
