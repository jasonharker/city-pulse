// Package engine works out what happened at each place from its records. It is
// pure: the same input always gives the same events. Every night it works all
// of them out again, then compares them with the events already known, so a
// mistake is retracted once the records or the matching no longer support it.
package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// Window is how far apart two things at one place can be and still belong together.
const Window = 180 * 24 * time.Hour

// Kind is a kind of event.
type Kind string

// The kinds of event, most telling first. Reports list them in this order.
const (
	Turnover     Kind = "turnover"
	BuildOut     Kind = "build-out"
	Arrived      Kind = "arrived"
	Departed     Kind = "departed"
	WorkStarted  Kind = "work started"
	WorkFinished Kind = "work finished"
	Downgraded   Kind = "downgraded"
	Recovered    Kind = "recovered"
)

// Kinds is every kind, in report order.
var Kinds = []Kind{Turnover, BuildOut, Arrived, Departed, WorkStarted, WorkFinished, Downgraded, Recovered}

// Record is one source record the engine reads, with every version stored of it.
type Record struct {
	Source, ID  string
	Kind        string // "license", "permit" (commercial only) or "inspection"
	PlaceID     string
	Address     string // the place's
	BusinessID  string
	Business    string // the business's name
	BusinessKey string // for an inspection, the health permit
	Versions    []Version
	Withdrawn   *time.Time // set while the source does not publish the record
}

// Version is one stored version of a record, oldest first in Record.Versions.
type Version struct {
	Status     string
	Seen       time.Time
	Initial    bool // from the source's initial load, or a move between its feeds: Seen says nothing about when it happened
	Start, End *time.Time
}

// Ref names the record across rebuilds.
func (r *Record) Ref() string { return r.Source + "/" + r.ID }

// Event is something that happened at a place or to a business.
type Event struct {
	ID       string // kind and anchor records; never the business ID, which can change
	Kind     Kind
	PlaceID  string
	Address  string
	Business string
	Newcomer string // for a turnover, the business that arrived

	// Records are the records it rests on, and Parts the IDs of the events it
	// rests on. The first record (the first two, for a turnover) is its anchor.
	Records, Parts []string

	Happened  time.Time
	Known     time.Time  // the night it was first worked out
	Retracted *time.Time // the night it stopped being supported
	Reported  bool       // the owner has been told, or there is nothing to tell

	businessID string // good for one run only: it can change when matching improves
}

// anchors are the records that identify the event.
func (e *Event) anchors() []string {
	if e.Kind == Turnover {
		return e.Records[:2]
	}
	return e.Records[:1]
}

func (e *Event) identify() { e.ID = string(e.Kind) + ":" + strings.Join(e.anchors(), ">") }

// Input is everything one night's run reads.
type Input struct {
	Records []Record
	Known   []Event              // every event stored so far, retracted ones included
	Loaded  map[string]time.Time // the night of each license source's initial load
	Tonight time.Time
}

// Result is one night's run.
type Result struct {
	Events    []Event        // everything to store: tonight's events, then the retracted ones
	New       int            // events that became known tonight
	Retracted int            // events retracted tonight
	Unknown   map[string]int // license statuses the engine does not recognise, with counts
}

// Run works out every event and compares them with the known ones.
func Run(in Input) Result {
	in.Tonight = day(in.Tonight)
	c := newCity(in)
	c.arrivalsAndDepartures()
	c.work()
	c.grades()
	c.turnovers()
	c.buildOuts()
	res := compare(c.events, in.Known, in.Tonight)
	res.Unknown = c.unknown
	return res
}

// compare carries over what is known about tonight's events and retracts the
// known events that tonight's no longer include.
func compare(tonight, known []Event, now time.Time) Result {
	slices.SortFunc(tonight, func(a, b Event) int { return cmp.Compare(a.ID, b.ID) })
	known = slices.Clone(known)
	slices.SortFunc(known, func(a, b Event) int { return cmp.Compare(a.ID, b.ID) })

	same := match(tonight, known)
	var res Result
	kept := make([]bool, len(known))
	ids := make(map[string]bool, len(tonight))
	for i := range tonight {
		e := &tonight[i]
		ids[e.ID] = true
		if k := same[i]; k >= 0 {
			kept[k] = true
			e.Known, e.Reported = known[k].Known, known[k].Reported
			continue
		}
		e.Known = now
		res.New++
	}
	res.Events = tonight
	for k, e := range known {
		if kept[k] || ids[e.ID] { // ids: a retracted event that came back is tonight's now
			continue
		}
		if e.Retracted == nil {
			e.Retracted = &now
			e.Reported = !e.Reported // tell the owner only if they heard of it
			res.Retracted++
		}
		res.Events = append(res.Events, e)
	}
	return res
}

// match pairs each of tonight's events with the known event it continues, or
// -1. The same ID is the same event. Failing that, a known event continues as
// one of its kind that rests on all its anchors: an earlier license turned up,
// or two businesses became one. Both slices are sorted by ID.
func match(tonight, known []Event) []int {
	same := make([]int, len(tonight))
	byID := make(map[string]int, len(tonight))
	for i := range tonight {
		same[i] = -1
		byID[tonight[i].ID] = i
	}
	var rest []int
	for k := range known {
		if known[k].Retracted != nil {
			continue
		}
		if i, ok := byID[known[k].ID]; ok {
			same[i] = k
		} else {
			rest = append(rest, k)
		}
	}
	type at struct {
		kind Kind
		ref  string
	}
	restsOn := map[at][]int{}
	for i := range tonight {
		if same[i] < 0 {
			for _, r := range tonight[i].Records {
				restsOn[at{tonight[i].Kind, r}] = append(restsOn[at{tonight[i].Kind, r}], i)
			}
		}
	}
	for _, k := range rest {
		anchors := known[k].anchors()
		for _, i := range restsOn[at{known[k].Kind, anchors[0]}] {
			if same[i] < 0 && containsAll(tonight[i].Records, anchors) {
				same[i] = k
				break
			}
		}
	}
	return same
}

func containsAll(s, want []string) bool {
	return !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(s, w) })
}

// day is the start of t's UTC day. The nightly run falls on the same date in
// Las Vegas and in UTC.
func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func apart(a, b time.Time) time.Duration { return a.Sub(b).Abs() }

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
