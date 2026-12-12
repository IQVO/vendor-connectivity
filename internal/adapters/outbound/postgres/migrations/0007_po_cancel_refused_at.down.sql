-- The cancel refusal and the held cancel request of a purchase order (ADR 0017), reversed.

ALTER TABLE purchase_orders
    DROP COLUMN IF EXISTS cancel_request_reason,
    DROP COLUMN IF EXISTS cancel_requested_at,
    DROP COLUMN IF EXISTS cancel_refused_at;
