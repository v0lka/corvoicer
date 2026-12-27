ALTER TABLE rooms ADD COLUMN broadcast_state TEXT NOT NULL DEFAULT 'owner' CHECK (broadcast_state IN ('owner','pending','accepted','revoking'));
ALTER TABLE rooms ADD COLUMN delegate_session_id TEXT NOT NULL DEFAULT '';
ALTER TABLE rooms ADD COLUMN broadcast_version INTEGER NOT NULL DEFAULT 0;

-- Invalidate the assignment in the same commit as leave/kick, even for
-- a rapid rejoin. A claimed slot stays reserved until ingress deletion.
CREATE TRIGGER broadcast_exit AFTER UPDATE OF left_at ON participant_sessions
WHEN OLD.left_at IS NULL AND NEW.left_at IS NOT NULL
BEGIN
  UPDATE rooms
  SET delegate_session_id='', broadcast_version=broadcast_version+1,
      broadcast_state=CASE WHEN active_stream_session_id IS NULL THEN 'owner' ELSE 'revoking' END
  WHERE room_id=NEW.room_id AND NEW.participant_session_id IN (owner_session_id,delegate_session_id); END;

CREATE TRIGGER broadcast_close AFTER UPDATE OF status ON rooms
WHEN NEW.status='closed'
BEGIN
  UPDATE rooms
  SET delegate_session_id='', broadcast_version=broadcast_version+1,
      broadcast_state=CASE WHEN active_stream_session_id IS NULL THEN 'owner' ELSE 'revoking' END
  WHERE room_id=NEW.room_id; END;
