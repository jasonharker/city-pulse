package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/jasonharker/city-pulse/internal/resolve/business"
)

// city is one run in progress: the records, grouped the ways the rules need,
// and the events so far. Rules run in order; later ones read earlier events.
type city struct {
	in       Input
	tenants  []tenant
	atPlace  map[string][]license // by place ID
	inUnits  map[string][]license // by building, the licenses in its units
	watching time.Time            // from here on, every license source had been loaded
	unknown  map[string]int
	events   []Event
	byKind   map[Kind]map[string][]int // event indexes by place ID
}

// tenant is one business at one place, with its licenses there.
type tenant struct {
	place, business string
	licenses        []license
}

func newCity(in Input) *city {
	c := &city{in: in, atPlace: map[string][]license{}, inUnits: map[string][]license{},
		unknown: map[string]int{}, byKind: map[Kind]map[string][]int{}}
	for _, t := range in.Loaded {
		c.watching = later(c.watching, day(t))
	}
	type key struct{ place, business string }
	index := map[key]int{}
	for i := range in.Records {
		r := &in.Records[i]
		if r.Kind != "license" || r.PlaceID == "" || r.BusinessID == "" || len(r.Versions) == 0 {
			continue
		}
		l := readLicense(r, in.Tonight, func(s string) { c.unknown[s]++ })
		k := key{r.PlaceID, r.BusinessID}
		j, ok := index[k]
		if !ok {
			j = len(c.tenants)
			index[k] = j
			c.tenants = append(c.tenants, tenant{place: r.PlaceID, business: r.BusinessID})
		}
		c.tenants[j].licenses = append(c.tenants[j].licenses, l)
		c.atPlace[r.PlaceID] = append(c.atPlace[r.PlaceID], l)
		if b := building(r.PlaceID); b != r.PlaceID {
			c.inUnits[b] = append(c.inUnits[b], l)
		}
	}
	return c
}

// building is the place ID of the building a unit is in: place IDs are
// number|dir|street|unit.
func building(place string) string { return place[:strings.LastIndexByte(place, '|')+1] }

// add records an event resting on recs, anchors first.
func (c *city) add(e Event, recs ...*Record) {
	for _, r := range recs {
		e.Records = append(e.Records, r.Ref())
	}
	e.PlaceID, e.Address, e.businessID = recs[0].PlaceID, recs[0].Address, recs[0].BusinessID
	e.identify()
	c.put(e)
}

func (c *city) put(e Event) {
	if c.byKind[e.Kind] == nil {
		c.byKind[e.Kind] = map[string][]int{}
	}
	c.byKind[e.Kind][e.PlaceID] = append(c.byKind[e.Kind][e.PlaceID], len(c.events))
	c.events = append(c.events, e)
}

// onceLicensed reports whether any business ever held or sought a license at a
// place or in its units. Homes and apartments mostly never see one.
func (c *city) onceLicensed(place string) bool {
	return len(c.atPlace[place])+len(c.inUnits[place]) > 0
}

// vacantAt reports whether no business but except holds a live license at a
// place. A building recorded without a unit is vacant only if its units are.
func (c *city) vacantAt(place string, t time.Time, except string) bool {
	occupied := func(l license) bool { return l.rec.BusinessID != except && l.liveAt(t) }
	return !slices.ContainsFunc(c.atPlace[place], occupied) && !slices.ContainsFunc(c.inUnits[place], occupied)
}

func (c *city) arrivalsAndDepartures() {
	for _, t := range c.tenants {
		c.arrival(t)
		c.departure(t)
	}
}

// arrival dates a business from its first license at the place. One undated
// license from before city-pulse means it was already there, nobody knows since when.
func (c *city) arrival(t tenant) {
	var ls []license
	for _, l := range t.licenses {
		if l.denied {
			continue
		}
		if l.arrived == nil {
			return
		}
		ls = append(ls, l)
	}
	if len(ls) == 0 {
		return
	}
	slices.SortFunc(ls, func(a, b license) int {
		return cmp.Or(a.arrived.Compare(*b.arrived), cmp.Compare(a.rec.Ref(), b.rec.Ref()))
	})
	c.add(Event{Kind: Arrived, Business: ls[0].rec.Business, Happened: *ls[0].arrived}, records(ls)...)
}

// departure is the night a business's last live license at the place ended.
func (c *city) departure(t tenant) {
	var ls []license
	for _, l := range t.licenses {
		if _, ok := l.endedOn(); ok {
			ls = append(ls, l)
		} else if len(l.spans) > 0 {
			return // still live
		}
	}
	if len(ls) == 0 {
		return
	}
	slices.SortFunc(ls, func(a, b license) int {
		x, _ := a.endedOn()
		y, _ := b.endedOn()
		return cmp.Or(y.Compare(x), cmp.Compare(a.rec.Ref(), b.rec.Ref()))
	})
	left, _ := ls[0].endedOn()
	c.add(Event{Kind: Departed, Business: ls[0].rec.Business, Happened: left}, records(ls)...)
}

func records(ls []license) []*Record {
	out := make([]*Record, len(ls))
	for i, l := range ls {
		out[i] = l.rec
	}
	return out
}

// work reads commercial permits: issued is work started, closed is work finished.
func (c *city) work() {
	for i := range c.in.Records {
		r := &c.in.Records[i]
		if r.Kind != "permit" || r.PlaceID == "" || len(r.Versions) == 0 {
			continue
		}
		if t := r.Versions[len(r.Versions)-1].Start; t != nil && !t.After(c.in.Tonight) {
			c.add(Event{Kind: WorkStarted, Happened: day(*t)}, r)
		}
		if t, ok := finishedOn(r); ok && !t.After(c.in.Tonight) {
			c.add(Event{Kind: WorkFinished, Happened: t}, r)
		}
	}
}

// finishedOn is a closed permit's completion date or, without one, the night
// it went from open to closed. The City's current feed leaves the date out even
// for permits its archive dated, so any version's date will do. A permit first
// seen already closed, with no date, was finished nobody knows when.
func finishedOn(r *Record) (time.Time, bool) {
	closed := func(v Version) bool { return strings.EqualFold(v.Status, "Closed") }
	if !closed(r.Versions[len(r.Versions)-1]) {
		return time.Time{}, false
	}
	for _, v := range slices.Backward(r.Versions) {
		if v.End != nil {
			return day(*v.End), true
		}
	}
	first := slices.IndexFunc(r.Versions, closed)
	return day(r.Versions[first].Seen), first > 0 && !r.Versions[first].Initial
}

// grades follows each health permit's letter grades in date order.
func (c *city) grades() {
	permits := map[string][]*Record{}
	var keys []string
	for i := range c.in.Records {
		r := &c.in.Records[i]
		if r.Kind != "inspection" || len(r.Versions) == 0 || inspected(r) == nil || inspected(r).After(c.in.Tonight) {
			continue
		}
		if permits[r.BusinessKey] == nil {
			keys = append(keys, r.BusinessKey)
		}
		permits[r.BusinessKey] = append(permits[r.BusinessKey], r)
	}
	for _, k := range keys {
		rs := permits[k]
		slices.SortFunc(rs, func(a, b *Record) int {
			return cmp.Or(inspected(a).Compare(*inspected(b)), cmp.Compare(a.Ref(), b.Ref()))
		})
		c.followGrades(rs)
	}
}

func (c *city) followGrades(rs []*Record) {
	var down *Record
	for _, r := range rs {
		e := Event{Business: r.Business, Happened: day(*inspected(r))}
		switch r.Versions[len(r.Versions)-1].Status {
		case `"B" Downgrade`, `"C" Downgrade`:
			down = r
			e.Kind = Downgraded
			c.add(e, r)
		case `"A" Grade`:
			if down != nil {
				e.Kind = Recovered
				c.add(e, r, down)
				down = nil
			}
		}
	}
}

func inspected(r *Record) *time.Time { return r.Versions[len(r.Versions)-1].Start }

// turnovers pairs departures with arrivals of another business at the same
// place, closest in time first, each used once.
func (c *city) turnovers() {
	type pair struct {
		left, came int
		gap        time.Duration
	}
	var pairs []pair
	for place, lefts := range c.byKind[Departed] {
		for _, l := range lefts {
			for _, a := range c.byKind[Arrived][place] {
				gap := apart(c.events[l].Happened, c.events[a].Happened)
				if gap <= Window && c.handedOver(l, a) {
					pairs = append(pairs, pair{l, a, gap})
				}
			}
		}
	}
	slices.SortFunc(pairs, func(x, y pair) int {
		return cmp.Or(cmp.Compare(x.gap, y.gap), cmp.Compare(c.events[x.left].ID, c.events[y.left].ID),
			cmp.Compare(c.events[x.came].ID, c.events[y.came].ID))
	})
	used := map[int]bool{}
	for _, p := range pairs {
		if used[p.left] || used[p.came] {
			continue
		}
		used[p.left], used[p.came] = true, true
		left, came := c.events[p.left], c.events[p.came]
		e := Event{Kind: Turnover, PlaceID: left.PlaceID, Address: left.Address,
			Business: left.Business, Newcomer: came.Business,
			Happened: later(left.Happened, came.Happened), Parts: []string{left.ID, came.ID}}
		e.Records = append([]string{left.Records[0], came.Records[0]}, left.Records[1:]...)
		e.Records = append(e.Records, came.Records[1:]...)
		e.identify()
		c.put(e)
	}
}

// handedOver reports whether events l and a are two businesses, with the place
// otherwise vacant once both had happened.
func (c *city) handedOver(l, a int) bool {
	left, came := c.events[l], c.events[a]
	return left.businessID != came.businessID && !alike(left.Business, came.Business) &&
		c.vacantAt(left.PlaceID, later(left.Happened, came.Happened), came.businessID)
}

// alike reports whether two names at one place look like one business renamed
// or relicensed, which resolve keeps apart: one name contains the other once
// spaces are gone, or they share two words that are at least half of the shorter.
func alike(a, b string) bool {
	x, y := strings.Fields(business.NormName(a)), strings.Fields(business.NormName(b))
	if len(x) == 0 || len(y) == 0 {
		return false
	}
	short, long := strings.Join(x, ""), strings.Join(y, "")
	if len(short) > len(long) {
		short, long = long, short
	}
	if len(short) >= 5 && strings.Contains(long, short) {
		return true
	}
	shared := 0
	for _, w := range x {
		// Half the valley's businesses are named after it.
		if len(w) > 2 && w != "las" && w != "vegas" && w != "and" && slices.Contains(y, w) {
			shared++
		}
	}
	return shared >= 2 && 2*shared >= min(len(x), len(y))
}

// buildOuts marks work that started at a vacant place, or near an arrival.
func (c *city) buildOuts() {
	for place, starts := range c.byKind[WorkStarted] {
		for _, s := range starts {
			work := c.events[s]
			e := Event{Kind: BuildOut, PlaceID: work.PlaceID, Address: work.Address,
				Happened: work.Happened, Records: slices.Clone(work.Records), Parts: []string{work.ID}}
			if a, ok := c.nearestArrival(place, work.Happened); ok {
				e.Business = a.Business
				e.Records = append(e.Records, a.Records[0])
				e.Parts = append(e.Parts, a.ID)
			} else if work.Happened.Before(c.watching) || !c.onceLicensed(place) || !c.vacantAt(place, work.Happened, "") {
				continue
			}
			e.identify()
			c.put(e)
		}
	}
}

func (c *city) nearestArrival(place string, t time.Time) (best Event, ok bool) {
	for _, i := range c.byKind[Arrived][place] {
		e := c.events[i]
		gap := apart(e.Happened, t)
		if gap > Window {
			continue
		}
		if b := apart(best.Happened, t); !ok || gap < b || gap == b && e.ID < best.ID {
			best, ok = e, true
		}
	}
	return best, ok
}
