-- A consumer is a named read model of one aggregate type.
CREATE TABLE events_consumers (
  name TEXT PRIMARY KEY,
  aggregate_type TEXT NOT NULL
);

-- One row per consumer and event, written with the event and deleted once the consumer handled it.
CREATE TABLE events_deliveries (
  consumer TEXT NOT NULL REFERENCES events_consumers (name) ON DELETE CASCADE,
  event_id UUID NOT NULL REFERENCES events (event_id) ON DELETE CASCADE,
  aggregate_type TEXT NOT NULL,
  aggregate_id UUID NOT NULL,
  aggregate_version INT NOT NULL,

  attempts INT NOT NULL DEFAULT 0,
  next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  failed_at TIMESTAMPTZ,
  last_error TEXT,

  PRIMARY KEY (consumer, event_id)
);

-- to find the oldest event of an aggregate a consumer still waits for
CREATE INDEX events_deliveries_aggregate_idx ON events_deliveries (consumer, aggregate_type, aggregate_id, aggregate_version);
-- to find what is due
CREATE INDEX events_deliveries_due_idx ON events_deliveries (consumer, next_attempt_at) WHERE failed_at IS NULL;
