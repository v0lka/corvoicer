package domain

import "time"

// CinemaSession is private to the server. Keys are participant credentials.
// Only a viewer-specific projection may be returned over HTTP.
type CinemaSession struct {
	Version        int64
	ContextVersion int64
	Phase          string
	Title          string
	Reason         string
	Deadline       *time.Time
	ResumeFrom     string
	Seats          map[string]CinemaSeat
	Poll           *FilmPoll
}

type CinemaSeat struct {
	Status  string
	Request string
	Issue   string
}

type FilmPoll struct {
	Question string
	Options  []string
	Votes    map[string]int
	Closed   bool
	Winner   int // one-based, zero means undecided
}
