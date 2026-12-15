-- needs the tables of set a: set a runs first
CREATE TABLE b_table (
  a_id INT REFERENCES a_table (id)
);
