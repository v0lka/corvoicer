CREATE TABLE cinema_sessions (
  room_id TEXT PRIMARY KEY REFERENCES rooms(room_id) ON DELETE CASCADE,
  snapshot TEXT NOT NULL,
  host_left INTEGER NOT NULL DEFAULT 0
);

-- Remember even an exit followed by immediate rejoin between two reads.
CREATE TRIGGER cinema_host_exit AFTER UPDATE OF left_at ON participant_sessions
WHEN OLD.left_at IS NULL AND NEW.left_at IS NOT NULL AND NEW.role = 'owner'
BEGIN UPDATE cinema_sessions SET host_left=1 WHERE room_id=NEW.room_id; END;
