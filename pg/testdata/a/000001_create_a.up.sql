-- needs the library tables: the library set runs first
CREATE TABLE a_table (
  id INT PRIMARY KEY,
  event_id UUID REFERENCES events (event_id)
);
