package engine

import (
	"strings"
	"time"
)

// standing is what a license status says about the license.
type standing int

const (
	unknown standing = iota
	pending          // applied for, not granted
	denied
	live // granted and in force; paying late or suspended still counts
	ended
)

var liveStatuses = map[string]bool{
	"licensed": true, "permit issued": true, "conditional permit issued": true,
	"temporary license": true, "limited license": true, "delinquent": true,
	"license suspended": true, "temporary license suspended": true, "suspend": true, "suspended": true,
	"active": true, "temp active": true, "issued": true,
}

// standingOf reads a status. Agencies publish compounds: "License Denied-Closed"
// was never granted, and "Revoked - Delinquent" is over.
func standingOf(status string) standing {
	s := strings.ToLower(strings.TrimSpace(status))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("denied"):
		return denied
	// Collections: such businesses are inspected as rarely as closed ones.
	case has("closed", "revoked", "expired", "inactive", "cancel", "out of business", "collections"):
		return ended
	case has("pending"):
		return pending
	case liveStatuses[s]:
		return live
	}
	return unknown
}

// span is a stretch of nights a license was live: from, up to but not
// including to. A zero from is before city-pulse; a nil to is still live.
type span struct {
	from time.Time
	to   *time.Time
}

func (s span) covers(t time.Time) bool { return !t.Before(s.from) && (s.to == nil || t.Before(*s.to)) }

// license is what a license record's versions add up to.
type license struct {
	rec    *Record
	spans  []span
	denied bool // turned down without ever being granted
	// arrived is when the license first showed; nil if it predates city-pulse
	// and its source gives no date.
	arrived *time.Time
}

func (l *license) liveAt(t time.Time) bool {
	for _, s := range l.spans {
		if s.covers(t) {
			return true
		}
	}
	return false
}

// endedOn is when the license last stopped being live; ok is false if it still
// is, or never was while city-pulse watched.
func (l *license) endedOn() (t time.Time, ok bool) {
	if len(l.spans) == 0 || l.spans[len(l.spans)-1].to == nil {
		return t, false
	}
	return *l.spans[len(l.spans)-1].to, true
}

// readLicense follows a license through its versions. note is called with each
// status it does not recognise; such a status leaves the license as it was.
func readLicense(r *Record, tonight time.Time, note func(string)) license {
	l := license{rec: r}
	var open *span
	stop := func(t time.Time) {
		if open != nil {
			t = later(t, open.from)
			open.to = &t
			l.spans = append(l.spans, *open)
			open = nil
		}
	}
	for _, v := range r.Versions {
		st := standingOf(v.Status)
		if st == unknown {
			note(v.Status)
			continue
		}
		if st == live && expired(v, v.Seen) {
			st = ended
		}
		l.denied = st == denied && open == nil && len(l.spans) == 0
		switch st {
		case live:
			if open == nil {
				open = &span{from: liveFrom(v)}
			}
		case ended, denied:
			stop(endOf(v))
		}
	}
	last := r.Versions[len(r.Versions)-1]
	switch {
	case expired(last, tonight):
		stop(day(*last.End))
	case r.Withdrawn != nil:
		stop(day(*r.Withdrawn))
	}
	if open != nil {
		l.spans = append(l.spans, *open)
	}
	l.arrived = arrivedOn(r, tonight)
	return l
}

// endOf is when a license seen over in v ended: its end date, or the night it
// was seen if that is earlier or the source gives no date.
func endOf(v Version) time.Time {
	if v.End != nil && v.End.Before(v.Seen) {
		return day(*v.End)
	}
	return day(v.Seen)
}

func expired(v Version, at time.Time) bool { return v.End != nil && !day(*v.End).After(day(at)) }

func liveFrom(v Version) time.Time {
	switch {
	case !v.Initial:
		return day(v.Seen)
	case v.Start != nil:
		return day(*v.Start)
	}
	return time.Time{}
}

// arrivedOn is the night the license was first seen or, for one already in the
// initial load, its own start date.
func arrivedOn(r *Record, tonight time.Time) *time.Time {
	if !r.Versions[0].Initial {
		t := day(r.Versions[0].Seen)
		return &t
	}
	var first *time.Time
	for _, v := range r.Versions {
		if v.Start == nil || v.Start.After(tonight) {
			continue
		}
		if t := day(*v.Start); first == nil || t.Before(*first) {
			first = &t
		}
	}
	return first
}
