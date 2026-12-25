ALTER TABLE events_deliveries DROP COLUMN IF EXISTS queued_at;
ALTER TABLE events_consumers DROP COLUMN IF EXISTS paused;
