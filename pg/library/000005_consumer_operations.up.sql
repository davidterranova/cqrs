ALTER TABLE events_consumers ADD COLUMN paused BOOLEAN NOT NULL DEFAULT false;
-- since when a delivery waits
ALTER TABLE events_deliveries ADD COLUMN queued_at TIMESTAMPTZ NOT NULL DEFAULT now();
