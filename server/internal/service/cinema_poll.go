package service

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vkochetkov/corvoicer/server/internal/domain"
)

func totals(p *domain.FilmPoll) []int {
	counts := make([]int, len(p.Options))
	for _, vote := range p.Votes {
		counts[vote-1]++
	}
	return counts
}

func updatePoll(c *domain.CinemaSession, cmd CinemaCommand) (bool, error) {
	p := c.Poll
	if cmd.Action == "poll" {
		if p != nil && (!p.Closed || p.Winner == 0) {
			return false, domain.ErrCinemaPhase
		}
		options := slices.Clone(cmd.Options)
		for i, o := range options {
			options[i] = strings.TrimSpace(o)
		}
		c.Poll = &domain.FilmPoll{Question: cmd.Value, Options: options, Votes: map[string]int{}}
		return true, nil
	}
	if p == nil || p.Closed != (cmd.Action == "decide") {
		return false, domain.ErrCinemaPhase
	}
	if cmd.Choice > len(p.Options) {
		return false, domain.ErrCinemaAction
	}
	switch cmd.Action {
	case "vote":
		if p.Votes[cmd.ParticipantSessionID] == cmd.Choice {
			return false, nil
		}
		p.Votes[cmd.ParticipantSessionID] = cmd.Choice
	case "close_poll":
		p.Closed = true
		counts := totals(p)
		max := slices.Max(counts)
		for i, n := range counts {
			if n != max {
				continue
			}
			if p.Winner != 0 {
				p.Winner = 0
				break
			}
			p.Winner = i + 1
		}
	case "decide":
		counts := totals(p)
		if p.Winner != 0 || counts[cmd.Choice-1] != slices.Max(counts) {
			return false, domain.ErrCinemaPhase
		}
		p.Winner = cmd.Choice
	}
	return true, nil
}

func cinemaView(c *domain.CinemaSession, people []domain.ParticipantSession, actor string, host bool, now time.Time) CinemaView {
	v := CinemaView{Version: c.Version, ContextVersion: c.ContextVersion, Phase: c.Phase, Title: c.Title, Reason: c.Reason, Deadline: c.Deadline, ServerTime: now}
	// The roster is ordered by identity, matching the same-name labels in Team.
	count, seen := map[string]int{}, map[string]int{}
	for _, p := range people {
		count[strings.ToLower(strings.TrimSpace(p.DisplayName))]++
	}
	for _, p := range people {
		seat := c.Seats[p.ParticipantSessionID]
		self := p.ParticipantSessionID == actor
		name := p.DisplayName
		key := strings.ToLower(strings.TrimSpace(name))
		if count[key] > 1 {
			seen[key]++
			name = fmt.Sprintf("%s · %d", name, seen[key])
		}
		person := CinemaPerson{Name: name, Self: self, Host: p.Role == "owner", Status: seat.Status}
		if host || self {
			person.Issue = seat.Issue
			person.Request = seat.Request
		}
		v.People = append(v.People, person)
	}
	if p := c.Poll; p != nil {
		v.Poll = &CinemaPoll{Question: p.Question, Options: p.Options, Choice: p.Votes[actor], Winner: p.Winner}
		if p.Closed {
			v.Poll.Totals = totals(p)
		}
	}
	return v
}
