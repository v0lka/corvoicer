package domain

import "errors"

var ErrChatAccess = errors.New("chat access denied")
var ErrChatAction = errors.New("invalid chat command")

type ChatCommand struct {
	Session string `json:"participant_session_id"`
	Action  string `json:"action"`
	ID      string `json:"message_id,omitempty"`
	Text    string `json:"text,omitempty"`
	Emoji   string `json:"emoji,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
	After   int64  `json:"after,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Before  string `json:"before,omitempty"`
}

type ChatPage struct {
	Messages []ChatItem `json:"messages"`
	Revision int64      `json:"revision"`
	Pin      *ChatItem  `json:"pin"`
	More     bool       `json:"more"`
}

type ChatItem struct {
	ID        string     `json:"message_id"`
	Author    string     `json:"author_id"`
	ClientID  string     `json:"client_message_id"`
	Name      string     `json:"display_name"`
	Text      string     `json:"text"`
	Created   string     `json:"created_at"`
	ReplyTo   string     `json:"reply_to"`
	Quote     string     `json:"quote"`
	Mention   string     `json:"mention_id"`
	Edited    bool       `json:"edited"`
	Deleted   bool       `json:"deleted"`
	Revision  int64      `json:"revision"`
	Sequence  int64      `json:"sequence"`
	Reactions []Reaction `json:"reactions"`
}

type Reaction struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine"`
}
