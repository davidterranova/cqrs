-- Schema independent: the tables go to the first schema of the session's search_path.
CREATE TABLE events (
  event_id UUID PRIMARY KEY,
  event_type TEXT NOT NULL,
  event_issued_by TEXT NOT NULL,
  event_issued_at TIMESTAMP NOT NULL,

  aggregate_id UUID NOT NULL,
  aggregate_type TEXT NOT NULL,
  aggregate_version INT NOT NULL,

  event_data JSONB,

  -- one event per version of an aggregate: the guard against concurrent writers
  CONSTRAINT events_aggregate_version_key UNIQUE (aggregate_type, aggregate_id, aggregate_version)
);

CREATE INDEX events_aggregate_id_idx ON events (aggregate_id);
