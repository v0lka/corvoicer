package service

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
	"github.com/vkochetkov/corvoicer/server/internal/repository"
)

type CinemaService struct {
	streams *StreamService
	repo    repository.CinemaRepository
	now     func() time.Time
}

func NewCinemaService(repo repository.CinemaRepository, streams *StreamService) *CinemaService {
	return &CinemaService{repo: repo, streams: streams, now: time.Now}
}

type CinemaCommand struct {
	ParticipantSessionID string   `json:"participant_session_id"`
	Action               string   `json:"action"`
	Version              int64    `json:"version,omitempty"`
	Value                string   `json:"value,omitempty"`
	Minutes              int      `json:"minutes,omitempty"`
	Confirm              bool     `json:"confirm,omitempty"`
	Options              []string `json:"options,omitempty"`
	Choice               int      `json:"choice,omitempty"`
}

type CinemaView struct {
	Version        int64          `json:"version"`
	ContextVersion int64          `json:"context_version"`
	Phase          string         `json:"phase"`
	Title          string         `json:"title"`
	Reason         string         `json:"reason"`
	ServerTime     time.Time      `json:"server_time"`
	Deadline       *time.Time     `json:"deadline"`
	People         []CinemaPerson `json:"people"`
	Poll           *CinemaPoll    `json:"poll"`
}

type CinemaPerson struct {
	Name    string `json:"name"`
	Self    bool   `json:"self"`
	Host    bool   `json:"host"`
	Status  string `json:"status"`
	Request string `json:"request"`
	Issue   string `json:"issue"`
}

type CinemaPoll struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Choice   int      `json:"choice"`
	Totals   []int    `json:"totals,omitempty"`
	Winner   int      `json:"winner"`
}

func validLabel(text string, limit int) bool {
	return utf8.RuneCountInString(text) <= limit && strings.IndexFunc(text, unicode.IsControl) < 0
}

// Validate each action's payload independently of the caller's permissions.
func (cmd CinemaCommand) valid() bool {
	if cmd.Version < 0 || (cmd.Action != "sync" && cmd.Version == 0) || (cmd.Confirm && cmd.Action != "countdown") {
		return false
	}
	if cmd.Action != "poll" && cmd.Options != nil {
		return false
	}
	if cmd.Action != "vote" && cmd.Action != "decide" && cmd.Choice != 0 {
		return false
	}
	if cmd.Action != "break" && cmd.Action != "extend" && cmd.Minutes != 0 {
		return false
	}
	switch cmd.Action {
	case "sync":
		return cmd.Value == "" && cmd.Version == 0
	case "title", "collect":
		return validLabel(cmd.Value, 80)
	case "status":
		return slices.Contains([]string{"ready", "minute", "silent", "watching", "away", "returned"}, cmd.Value)
	case "issue":
		return slices.Contains([]string{"audio", "video", "stutter", ""}, cmd.Value)
	case "break", "extend":
		return (cmd.Minutes == 5 || cmd.Minutes == 10 || cmd.Minutes == 15) && validLabel(cmd.Value, 100) && (cmd.Action == "break" || cmd.Value == "")
	case "poll":
		if len(cmd.Options) < 2 || len(cmd.Options) > 6 || cmd.Value == "" || !validLabel(cmd.Value, 120) {
			return false
		}
		seen := map[string]bool{}
		for _, o := range cmd.Options {
			key := strings.ToLower(strings.TrimSpace(o))
			if key == "" || seen[key] || !validLabel(o, 80) {
				return false
			}
			seen[key] = true
		}
		return true
	case "vote", "decide":
		return cmd.Choice >= 1 && cmd.Choice <= 6 && cmd.Value == ""
	case "countdown", "cancel", "request", "withdraw", "later", "return", "finish", "close_poll":
		return cmd.Value == ""
	}
	return false
}

func (s *CinemaService) Execute(ctx context.Context, roomID string, cmd CinemaCommand) (CinemaView, error) {
	cmd.Value = strings.TrimSpace(cmd.Value)
	if !cmd.valid() {
		return CinemaView{}, domain.ErrCinemaAction
	}
	var view CinemaView
	var stopID string
	err := s.repo.UpdateCinema(ctx, roomID, func(room domain.Room, people []domain.ParticipantSession, c *domain.CinemaSession, left bool) error {
		now := s.now().UTC()
		actor := cmd.ParticipantSessionID
		i := slices.IndexFunc(people, func(p domain.ParticipantSession) bool { return p.ParticipantSessionID == actor })
		if i < 0 {
			return domain.ErrCinemaAccess
		}
		if room.Mode != domain.ModeCinema {
			return domain.ErrCinemaMode
		}
		if room.Status != "open" {
			return domain.ErrRoomClosed
		}
		if !room.ExpiresAt.After(now) {
			return domain.ErrRoomExpired
		}
		host := room.OwnerSessionID == actor && people[i].Role == "owner"
		previousPhase := c.Phase
		reconcileCinema(c, people, room.OwnerSessionID, left, now)
		if cmd.Action != "sync" {
			switch cmd.Action {
			case "vote", "request", "withdraw", "issue", "status":
			default:
				if !host {
					return domain.ErrNotOwner
				}
			}
			if cmd.Version != c.Version {
				return domain.ErrCinemaVersion
			}
			changed, err := applyCinema(c, cmd, now)
			if err != nil {
				return err
			}
			if changed {
				c.Version++
			}
		}
		// A personal answer may be retried after peers reply, never across a new phase or poll.
		if previousPhase != c.Phase || cmd.Action == "poll" || cmd.Action == "close_poll" {
			c.ContextVersion = c.Version
		}
		if cmd.Action == "finish" && previousPhase != "ended" && room.ActiveStreamSessionID != nil {
			stopID = *room.ActiveStreamSessionID
		}
		view = cinemaView(c, people, actor, host, now)
		return nil
	})
	// The transaction already blocked new starts. RetryStops also covers a failed deletion.
	if err == nil && stopID != "" && s.streams != nil {
		_ = s.streams.finishSlot(ctx, stopID)
	}
	return view, err
}

// Resolve absolute deadlines on the server, including after process restart.
// A break expiring never enters playback.
func reconcileCinema(c *domain.CinemaSession, people []domain.ParticipantSession, owner string, left bool, now time.Time) {
	if c.Phase == "" {
		c.Phase = "lobby"
	}
	seats := make(map[string]domain.CinemaSeat, len(people))
	for _, p := range people {
		id := p.ParticipantSessionID
		seat, ok := c.Seats[id]
		if !ok && c.Phase == "watching" {
			seat.Status = "watching"
		}
		seats[id] = seat
	}
	if !maps.Equal(c.Seats, seats) {
		c.Version++
		c.Seats = seats
	}
	if _, present := seats[owner]; (left || !present) && c.Phase != "ended" {
		endFilm(c)
		c.Version++
	}
	if c.Deadline == nil || now.Before(*c.Deadline) {
		return
	}
	switch c.Phase {
	case "countdown":
		c.Phase = "watching"
		c.Reason = ""
		for id, seat := range c.Seats {
			seat.Status = "watching"
			if seat.Issue == "audio" {
				seat.Status = "silent"
			}
			c.Seats[id] = seat
		}
	case "break":
		c.Phase = "waiting"
	}
	c.Deadline = nil
	c.Version++
}

func endFilm(c *domain.CinemaSession) {
	c.Phase = "ended"
	c.Deadline = nil
	c.Reason = ""
	for id := range c.Seats {
		c.Seats[id] = domain.CinemaSeat{}
	}
}

func applyCinema(c *domain.CinemaSession, cmd CinemaCommand, now time.Time) (bool, error) {
	if c.Phase == "ended" && !slices.Contains([]string{"collect", "title", "vote", "poll", "decide", "close_poll"}, cmd.Action) {
		return false, domain.ErrCinemaPhase
	}
	switch cmd.Action {
	case "poll", "vote", "decide", "close_poll":
		return updatePoll(c, cmd)
	case "status", "request", "withdraw", "issue":
		return updateSeat(c, cmd)
	case "title", "collect":
		if c.Phase != "lobby" && c.Phase != "ended" {
			return false, domain.ErrCinemaPhase
		}
		c.Title = cmd.Value
		if cmd.Action == "title" {
			c.Phase = "lobby"
			return true, nil
		}
		c.Phase = "checking"
		for id, seat := range c.Seats {
			seat.Status = ""
			if id == cmd.ParticipantSessionID {
				seat.Status = "ready"
			}
			c.Seats[id] = seat
		}
	case "countdown":
		if c.Phase != "checking" && c.Phase != "waiting" {
			return false, domain.ErrCinemaPhase
		}
		required := "ready"
		if c.Phase == "waiting" {
			required = "returned"
		}
		for _, seat := range c.Seats {
			if seat.Status != required && !cmd.Confirm {
				return false, domain.ErrCinemaPending
			}
		}
		c.ResumeFrom = c.Phase
		c.Phase = "countdown"
		end := now.Add(10 * time.Second)
		c.Deadline = &end
	case "cancel":
		if c.Phase != "countdown" {
			return false, domain.ErrCinemaPhase
		}
		c.Phase = c.ResumeFrom
		c.Deadline = nil
	case "later":
		changed := false
		for id, seat := range c.Seats {
			if seat.Request == "asked" {
				seat.Request = "later"
				c.Seats[id] = seat
				changed = true
			}
		}
		if !changed {
			return false, domain.ErrCinemaPhase
		}
	case "break":
		if c.Phase != "watching" {
			return false, domain.ErrCinemaPhase
		}
		c.Phase = "break"
		c.Reason = cmd.Value
		end := now.Add(time.Duration(cmd.Minutes) * time.Minute)
		c.Deadline = &end
		for id, seat := range c.Seats {
			seat.Request = ""
			seat.Status = "away"
			c.Seats[id] = seat
		}
	case "extend":
		if c.Phase != "break" && c.Phase != "waiting" {
			return false, domain.ErrCinemaPhase
		}
		start := now
		if c.Deadline != nil {
			start = *c.Deadline
		}
		end := start.Add(time.Duration(cmd.Minutes) * time.Minute)
		c.Deadline = &end
		c.Phase = "break"
	case "return":
		if c.Phase != "break" {
			return false, domain.ErrCinemaPhase
		}
		c.Phase = "waiting"
		c.Deadline = nil
	case "finish":
		endFilm(c)
	default:
		return false, domain.ErrCinemaAction
	}
	return true, nil
}

func updateSeat(c *domain.CinemaSession, cmd CinemaCommand) (bool, error) {
	id := cmd.ParticipantSessionID
	seat := c.Seats[id]
	switch cmd.Action {
	case "status":
		allowed := map[string][]string{
			"checking": {"ready", "minute", "silent"},
			"watching": {"watching", "away", "silent"},
			"break":    {"returned", "away", "silent"},
			"waiting":  {"returned", "away", "silent"},
		}
		if !slices.Contains(allowed[c.Phase], cmd.Value) {
			return false, domain.ErrCinemaPhase
		}
		seat.Status = cmd.Value
		if cmd.Value != "silent" && seat.Issue == "audio" {
			seat.Issue = ""
		}
	case "issue":
		seat.Issue = cmd.Value
	case "request", "withdraw":
		if c.Phase != "watching" {
			return false, domain.ErrCinemaPhase
		}
		if cmd.Action == "withdraw" {
			seat.Request = ""
		} else if seat.Request == "" {
			seat.Request = "asked"
		}
	}
	if seat == c.Seats[id] {
		return false, nil
	}
	c.Seats[id] = seat
	return true, nil
}
