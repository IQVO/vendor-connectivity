-- When a cancel request reached an acknowledged purchase order and was refused (ADR 0017).
-- NULL until then; the state does not change.
ALTER TABLE purchase_orders
    ADD COLUMN cancel_refused_at TIMESTAMPTZ;

-- A cancel request held while the acknowledgement is processing (ADR 0017):
-- both NULL unless the order is ACK_PROCESSING with a request pending; the
-- settling ack outcome answers it and clears both.
ALTER TABLE purchase_orders
    ADD COLUMN cancel_requested_at TIMESTAMPTZ,
    ADD COLUMN cancel_request_reason TEXT;
