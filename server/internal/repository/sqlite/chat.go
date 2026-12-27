package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

// Keep membership, target ownership, the write and the returned snapshot in
// one transaction. A sync cursor only advances past rows actually returned.
func (r *MessageRepo) Chat(ctx context.Context, room string, c domain.ChatCommand) (domain.ChatPage, error) {
	page := domain.ChatPage{Messages: []domain.ChatItem{}}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var actor string
	var owner bool
	err = tx.QueryRowContext(ctx, `SELECT p.public_id,p.participant_session_id=r.owner_session_id,r.chat_revision
 FROM participant_sessions p JOIN rooms r ON r.room_id=p.room_id
 WHERE p.participant_session_id=? AND p.room_id=? AND p.left_at IS NULL AND p.kicked=0
 AND r.status='open' AND r.expires_at>?`, c.Session, room, time.Now().UTC().Format(time.RFC3339)).Scan(&actor, &owner, &page.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return page, domain.ErrChatAccess
	}
	if err != nil {
		return page, fmt.Errorf("read chat membership: %w", err)
	}

	var ids []string
	switch c.Action {
	case "history", "search", "context", "sync":
		ids, page.More, err = chatIDs(ctx, tx, room, c)
	default:
		page.Revision++
		err = mutateChat(ctx, tx, room, actor, owner, page.Revision, c)
		if c.ID != "" {
			ids = []string{c.ID}
		}
	}
	if err != nil {
		return page, err
	}
	var pin string
	err = tx.QueryRowContext(ctx, `SELECT message_id FROM chat_pins WHERE room_id=?`, room).Scan(&pin)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return page, err
	}
	if len(ids) > 0 || pin != "" {
		if err = readItems(ctx, tx, room, actor, ids, pin, &page, c.Action == "search"); err != nil {
			return page, err
		}
	}
	if c.Action == "sync" && page.More {
		page.Revision = page.Messages[len(page.Messages)-1].Revision
	}
	return page, tx.Commit()
}

func mutateChat(ctx context.Context, tx *sql.Tx, room, actor string, owner bool, rev int64, c domain.ChatCommand) error {
	if c.Action == "pin" && !owner {
		return domain.ErrChatAccess
	}
	if c.ID != "" || c.Action != "pin" {
		var mine bool
		err := tx.QueryRowContext(ctx, `SELECT participant_session_id=? FROM chat_messages WHERE message_id=? AND room_id=? AND deleted=0`, c.Session, c.ID, room).Scan(&mine)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrChatAccess
		}
		if err != nil {
			return err
		}
		if (c.Action == "edit" || c.Action == "delete") && !mine {
			return domain.ErrChatAccess
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE rooms SET chat_revision=? WHERE room_id=?`, rev, room)
	if err != nil {
		return err
	}
	switch c.Action {
	case "pin":
		if c.ID == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM chat_pins WHERE room_id=?`, room)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO chat_pins VALUES(?,?) ON CONFLICT(room_id) DO UPDATE SET message_id=excluded.message_id`, room, c.ID)
		}
		return err
	case "edit":
		_, err = tx.ExecContext(ctx, `UPDATE chat_messages SET text=?,edited=1, revision=? WHERE message_id=?`, c.Text, rev, c.ID)
	case "delete":
		if _, err = tx.ExecContext(ctx, `DELETE FROM chat_pins WHERE message_id=?`, c.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM chat_reactions WHERE message_id=?`, c.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE chat_messages SET text='',deleted=1,edited=0,reply_to='',mention_id='',revision=? WHERE message_id=?`, rev, c.ID)
	case "react":
		if *c.Enabled {
			_, err = tx.ExecContext(ctx, `INSERT INTO chat_reactions VALUES(?,?,?) ON CONFLICT DO NOTHING`, c.ID, actor, c.Emoji)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM chat_reactions WHERE message_id=? AND public_id=? AND emoji=?`, c.ID, actor, c.Emoji)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE chat_messages SET revision=? WHERE message_id=?`, rev, c.ID)
		}
	default:
		return domain.ErrChatAction
	}
	return err
}

func visibleChat(text string) string {
	parts := strings.Split(text, "||")
	for i := 1; i < len(parts); i += 2 {
		parts[i] = " […] "
	}
	return strings.Join(parts, "")
}

func chatIDs(ctx context.Context, tx *sql.Tx, room string, c domain.ChatCommand) ([]string, bool, error) {
	var rows *sql.Rows
	var err error
	switch c.Action {
	case "sync":
		rows, err = tx.QueryContext(ctx, `SELECT message_id,'' FROM chat_messages WHERE room_id=? AND revision>? ORDER BY revision LIMIT ?`, room, c.After, c.Limit+1)
	case "context":
		rows, err = tx.QueryContext(ctx, `WITH target AS (SELECT sequence FROM chat_messages WHERE room_id=? AND message_id=?),
 older AS (SELECT message_id,sequence FROM chat_messages WHERE room_id=? AND sequence<=(SELECT * FROM target) ORDER BY sequence DESC LIMIT 6),
 newer AS (SELECT message_id,sequence FROM chat_messages WHERE room_id=? AND sequence>(SELECT * FROM target) ORDER BY sequence LIMIT 5)
 SELECT message_id,'' FROM (SELECT * FROM older UNION ALL SELECT * FROM newer) ORDER BY sequence DESC`, room, c.ID, room, room)
		c.Limit = 11
	default:
		limit := c.Limit + 1
		if c.Action == "search" {
			limit = -1
		}
		rows, err = tx.QueryContext(ctx, `SELECT message_id,text FROM chat_messages WHERE room_id=?
 AND (?='' OR sequence<(SELECT sequence FROM chat_messages WHERE room_id=? AND message_id=?))
 AND (?<>'search' OR deleted=0) ORDER BY sequence DESC LIMIT ?`, room, c.Before, room, c.Before, c.Action, limit)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var ids []string
	needle := strings.ToLower(c.Text)
	for rows.Next() {
		var id, text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, false, err
		}
		if c.Action == "search" && !strings.Contains(strings.ToLower(visibleChat(text)), needle) {
			continue
		}
		if len(ids) == c.Limit {
			return ids, true, nil
		}
		ids = append(ids, id)
	}
	return ids, false, rows.Err()
}

// Select one bounded page in its original order, plus the single pin.
// Quotes are projected from the current source, never copied on write.
func readItems(ctx context.Context, tx *sql.Tx, room, actor string, ids []string, pin string, page *domain.ChatPage, search bool) error {
	n := len(ids)
	if pin != "" && !search {
		ids = append(ids, pin)
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.message_id,p.public_id,p.display_name,m.client_message_id,m.text,m.created_at,
 m.reply_to,coalesce(q.text,''),m.mention_id,m.edited,m.deleted,m.revision,m.sequence,
 (SELECT json_group_array(json_object('emoji',emoji,'count',total,'mine',json(iif(mine,'true','false'))))
 FROM (SELECT emoji,count(*) total,max(public_id=?) mine FROM chat_reactions WHERE message_id=m.message_id GROUP BY emoji ORDER BY emoji))
 FROM json_each(?) j JOIN chat_messages m ON m.message_id=j.value
 JOIN participant_sessions p ON p.participant_session_id=m.participant_session_id
 LEFT JOIN chat_messages q ON q.message_id=m.reply_to AND q.room_id=m.room_id
 WHERE m.room_id=? ORDER BY j.key`, actor, string(data), room)
	if err != nil {
		return fmt.Errorf("read chat: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m domain.ChatItem
		var reactions string
		if err := rows.Scan(&m.ID, &m.Author, &m.Name, &m.ClientID, &m.Text, &m.Created, &m.ReplyTo, &m.Quote, &m.Mention, &m.Edited, &m.Deleted, &m.Revision, &m.Sequence, &reactions); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(reactions), &m.Reactions); err != nil {
			return err
		}
		m.Quote = visibleChat(m.Quote)
		if len(page.Messages) == n {
			page.Pin = &m
			continue
		}
		if search {
			m.Text = visibleChat(m.Text)
		}
		page.Messages = append(page.Messages, m)
	}
	return rows.Err()
}
