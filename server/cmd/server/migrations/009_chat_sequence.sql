-- Recover insertion order for existing messages, including same-second ties.
ALTER TABLE chat_messages ADD COLUMN sequence INTEGER NOT NULL DEFAULT 0;
WITH numbered AS MATERIALIZED (
  SELECT message_id, row_number() OVER (PARTITION BY room_id ORDER BY rowid) AS position
  FROM chat_messages
)
UPDATE chat_messages SET sequence = n.position
FROM numbered n WHERE chat_messages.message_id = n.message_id;
CREATE UNIQUE INDEX idx_chat_sequence ON chat_messages(room_id, sequence);
UPDATE rooms SET chat_revision = max(chat_revision, coalesce(
  (SELECT max(sequence) FROM chat_messages WHERE room_id=rooms.room_id), 0));

-- Only the insertion revision becomes the permanent position.
DROP TRIGGER chat_insert;
CREATE TRIGGER chat_insert AFTER INSERT ON chat_messages
BEGIN UPDATE rooms SET chat_revision=chat_revision+1 WHERE room_id=NEW.room_id; UPDATE chat_messages SET (revision,sequence)=( SELECT chat_revision,chat_revision FROM rooms WHERE room_id=NEW.room_id ) WHERE message_id=NEW.message_id; END;
