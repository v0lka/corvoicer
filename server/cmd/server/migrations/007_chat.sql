-- Pre-upgrade identities doubled as credentials. Preserve attribution but
-- never accept a session or invite from the old generation again.
UPDATE rooms SET status='closed';
ALTER TABLE participant_sessions ADD COLUMN public_id TEXT NOT NULL DEFAULT '';
UPDATE participant_sessions SET public_id='p_' || lower(hex(randomblob(16))), kicked=1, left_at=coalesce(left_at,strftime('%Y-%m-%dT%H:%M:%SZ','now'));
CREATE UNIQUE INDEX idx_public_id ON participant_sessions(public_id);

ALTER TABLE rooms ADD COLUMN chat_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chat_messages ADD COLUMN reply_to TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_messages ADD COLUMN mention_id TEXT NOT NULL DEFAULT '';
ALTER TABLE chat_messages ADD COLUMN edited INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chat_messages ADD COLUMN deleted INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chat_messages ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
CREATE INDEX idx_chat_changes ON chat_messages(room_id,revision);
CREATE TABLE chat_reactions (
  message_id TEXT NOT NULL REFERENCES chat_messages(message_id) ON DELETE CASCADE,
  public_id TEXT NOT NULL REFERENCES participant_sessions(public_id) ON DELETE CASCADE,
  emoji TEXT NOT NULL,
  PRIMARY KEY(message_id, public_id, emoji)
);
CREATE TABLE chat_pins (
  room_id TEXT PRIMARY KEY REFERENCES rooms(room_id) ON DELETE CASCADE,
  message_id TEXT NOT NULL REFERENCES chat_messages(message_id) ON DELETE CASCADE
);

CREATE TRIGGER chat_insert AFTER INSERT ON chat_messages
BEGIN UPDATE rooms SET chat_revision=chat_revision+1 WHERE room_id=NEW.room_id; UPDATE chat_messages SET revision=(SELECT chat_revision FROM rooms WHERE room_id=NEW.room_id) WHERE message_id=NEW.message_id; END;
