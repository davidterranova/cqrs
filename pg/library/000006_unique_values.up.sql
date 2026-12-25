-- a value held by one aggregate at a time
CREATE TABLE events_unique_values (
  scope TEXT NOT NULL,
  value TEXT NOT NULL,
  aggregate_type TEXT NOT NULL,
  aggregate_id UUID NOT NULL,

  PRIMARY KEY (scope, value)
);
