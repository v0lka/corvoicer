ALTER TABLE rooms ADD COLUMN name TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 80);
ALTER TABLE rooms ADD COLUMN mode TEXT NOT NULL DEFAULT 'stream' CHECK (mode IN ('stream', 'cinema'));
