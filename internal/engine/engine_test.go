package engine_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jasonharker/city-pulse/internal/engine"
	"github.com/jasonharker/city-pulse/internal/model"
	"github.com/jasonharker/city-pulse/internal/resolve"
)

// rec is a record as its source publishes it on one night.
type rec struct {
	id, name, addr, status string
	start, end             string // dates, or ""
}

// city plays nights of published records the way ingest stores them, resolves
// each night with the real pipeline and runs the engine on the result.
type city struct {
	t      *testing.T
	recs   map[string]*stored
	order  []string
	loaded map[string]time.Time
	known  []engine.Event
	last   engine.Input
}

type stored struct {
	rec
	engine.Record
}

func newCity(t *testing.T) *city {
	return &city{t: t, recs: map[string]*stored{}, loaded: map[string]time.Time{}}
}

func date(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func dateOrNil(s string) *time.Time {
	if s == "" {
		return nil
	}
	d := date(s)
	return &d
}

// kindOf reads a record's kind from its ID prefix: cc and clv licenses, permits, snhd inspections.
func kindOf(id string) (source, kind string) {
	switch src := id[:strings.IndexByte(id, ':')]; src {
	case "permit":
		return src, "permit"
	case "snhd":
		return src, "inspection"
	default:
		return src, "license"
	}
}

// night publishes a full snapshot. Sources named in failed published nothing
// usable, so their records stay as they were.
func (c *city) night(on string, rs []rec, failed ...string) engine.Result {
	c.t.Helper()
	now := date(on).Add(10 * time.Hour)
	seen, initial := map[string]bool{}, map[string]bool{}
	for _, r := range rs {
		src, kind := kindOf(r.id)
		if slices.Contains(failed, src) {
			continue
		}
		if _, ok := c.loaded[src]; !ok {
			c.loaded[src], initial[src] = now, true
		}
		seen[r.id] = true
		s := c.recs[r.id]
		if s == nil {
			s = &stored{Record: engine.Record{Source: src, ID: r.id, Kind: kind}}
			// The part before "." names the license holder or health permit.
			s.BusinessKey, _, _ = strings.Cut(r.id, ".")
			c.recs[r.id], c.order = s, append(c.order, r.id)
		}
		s.Withdrawn = nil
		if len(s.Versions) == 0 || s.rec != r {
			s.rec = r
			s.Versions = append(s.Versions, engine.Version{Status: r.status, Seen: now, Initial: initial[src],
				Start: dateOrNil(r.start), End: dateOrNil(r.end)})
		}
	}
	for id, s := range c.recs {
		if !seen[id] && s.Withdrawn == nil && !slices.Contains(failed, s.Source) {
			s.Withdrawn = &now
		}
	}
	return c.run(now)
}

// run resolves what is stored and runs the engine.
func (c *city) run(now time.Time) engine.Result {
	obs := make([]model.Obs, len(c.order))
	for i, id := range c.order {
		s := c.recs[id]
		obs[i] = model.Obs{ID: int64(i), Name: s.name, Address: s.addr, BusinessKey: s.BusinessKey, Status: s.status}
		if kindOf := s.Kind; kindOf == "permit" {
			obs[i].BusinessKey = ""
		}
	}
	res := resolve.Build(obs)
	in := engine.Input{Known: c.known, Loaded: map[string]time.Time{}, Tonight: now}
	for src, t := range c.loaded {
		if src == "cc" || src == "clv" {
			in.Loaded[src] = t
		}
	}
	for i, id := range c.order {
		r := c.recs[id].Record
		r.PlaceID, r.BusinessID = res.Links[i].PlaceID, res.Links[i].BusinessID
		r.Address, r.Business = c.recs[id].addr, c.recs[id].name
		in.Records = append(in.Records, r)
	}
	c.last = in
	out := engine.Run(in)
	c.known = out.Events
	return out
}

// lines writes events as "kind: who @ happened", with "retracted" in front when so.
func lines(es []engine.Event, kinds ...engine.Kind) []string {
	out := []string{}
	for _, e := range es {
		if len(kinds) > 0 && !slices.Contains(kinds, e.Kind) {
			continue
		}
		who := e.Business
		if e.Newcomer != "" {
			who += " -> " + e.Newcomer
		}
		s := fmt.Sprintf("%s: %s @ %s", e.Kind, who, e.Happened.Format(time.DateOnly))
		if e.Retracted != nil {
			s = "retracted " + s
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func check(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %s\n want %s", when, strings.Join(got, "\n      "), strings.Join(want, "\n      "))
	}
}

const shop = "100 S Main St"

var (
	bar   = rec{id: "cc:1.A", name: "Joes Bar", addr: shop, status: "Licensed", start: "2019-03-01"}
	taco  = rec{id: "cc:2.A", name: "Taco Place", addr: shop, status: "Pending"}
	other = rec{id: "cc:9.A", name: "Elsewhere", addr: "900 W Oak Ave", status: "Licensed", start: "2018-01-01"}
)

func with(r rec, change func(*rec)) rec { change(&r); return r }

func status(r rec, s string) rec { return with(r, func(r *rec) { r.status = s }) }

func TestTurnoverInEitherOrder(t *testing.T) {
	t.Run("departure first", func(t *testing.T) {
		c := newCity(t)
		c.night("2026-10-15", []rec{bar, other})
		got := c.night("2026-11-01", []rec{other})
		check(t, "bar gone", lines(got.Events), "arrived: Elsewhere @ 2018-01-01", "arrived: Joes Bar @ 2019-03-01", "departed: Joes Bar @ 2026-11-01")
		got = c.night("2026-12-01", []rec{other, taco})
		check(t, "taco in", lines(got.Events, engine.Turnover, engine.Departed),
			"departed: Joes Bar @ 2026-11-01", "turnover: Joes Bar -> Taco Place @ 2026-12-01")
		if got.New != 2 || got.Retracted != 0 {
			t.Errorf("new, retracted = %d, %d; want the arrival and the turnover only", got.New, got.Retracted)
		}
		for _, e := range got.Events {
			if e.Kind == engine.Turnover && (!slices.Equal(e.Records, []string{"cc/cc:1.A", "cc/cc:2.A"}) || len(e.Parts) != 2) {
				t.Errorf("turnover rests on %v and %v", e.Records, e.Parts)
			}
			if e.Kind == engine.Departed && !e.Known.Equal(date("2026-11-01")) {
				t.Errorf("departure known %v; want the night it was first worked out", e.Known)
			}
		}
	})
	t.Run("arrival first, licensed before the bar leaves", func(t *testing.T) {
		c := newCity(t)
		c.night("2026-10-15", []rec{bar, other})
		c.night("2026-11-01", []rec{bar, other, taco})
		got := c.night("2026-11-20", []rec{bar, other, status(taco, "Licensed")})
		check(t, "both there", lines(got.Events, engine.Turnover))
		got = c.night("2026-12-01", []rec{other, status(taco, "Licensed")})
		check(t, "bar gone", lines(got.Events, engine.Turnover), "turnover: Joes Bar -> Taco Place @ 2026-12-01")
	})
}

func TestTurnoverWindowAndVacancy(t *testing.T) {
	neighbour := rec{id: "cc:3.A", name: "Nail Salon", addr: shop, status: "Licensed", start: "2015-01-01"}
	for _, tt := range []struct {
		name     string
		always   []rec
		newcomer rec
		on       string
		want     bool
	}{
		{"180 days", []rec{other}, taco, "2027-04-30", true},
		{"181 days", []rec{other}, taco, "2027-05-01", false},
		{"a shared place", []rec{other, neighbour}, taco, "2026-12-01", false},
		{"a neighbour late with fees", []rec{other, status(neighbour, "Delinquent")}, taco, "2026-12-01", false},
		{"a neighbour already in collections", []rec{other, status(neighbour, "Collections")}, taco, "2026-12-01", true},
		{"a denied newcomer", []rec{other}, status(taco, "License Denied-Closed"), "2026-12-01", false},
		{"the same business again", []rec{other}, rec{id: "cc:4.A", name: "JOE'S BAR LLC", addr: shop, status: "Licensed"}, "2026-12-01", false},
		{"renamed", []rec{other}, with(taco, func(r *rec) { r.name = "Updated Joe S Bar" }), "2026-12-01", false},
		{"a name sharing only the city", []rec{other}, with(taco, func(r *rec) { r.name = "Las Vegas Tacos" }), "2026-12-01", true},
		{"another unit", []rec{other}, with(taco, func(r *rec) { r.addr = shop + " Ste 5" }), "2026-12-01", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newCity(t)
			c.night("2026-10-15", append([]rec{bar}, tt.always...))
			c.night("2026-11-01", tt.always)
			got := lines(c.night(tt.on, append([]rec{tt.newcomer}, tt.always...)).Events, engine.Turnover)
			if (len(got) == 1) != tt.want {
				t.Errorf("turnovers = %v, want one: %v", got, tt.want)
			}
		})
	}
}

func TestOneDepartureOneTurnover(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	c.night("2026-11-01", []rec{other})
	vape := rec{id: "cc:5.A", name: "Vape City", addr: shop, status: "Pending"}
	c.night("2026-11-10", []rec{other, vape})
	got := c.night("2026-11-20", []rec{other, vape, taco})
	check(t, "two applicants", lines(got.Events, engine.Turnover), "turnover: Joes Bar -> Vape City @ 2026-11-10")
}

func TestHowALicenseEnds(t *testing.T) {
	for _, tt := range []struct {
		name string
		then []rec
		want string // departure date, or "" for none
	}{
		{"withdrawn", nil, "2026-11-01"},
		{"closed", []rec{status(bar, "Closed")}, "2026-11-01"},
		{"revoked, compound", []rec{status(bar, "Revoked - Delinquent")}, "2026-11-01"},
		{"collections", []rec{status(bar, "Collections")}, "2026-11-01"},
		{"end date", []rec{with(bar, func(r *rec) { r.end = "2026-10-20" })}, "2026-10-20"},
		{"delinquent", []rec{status(bar, "Delinquent")}, ""},
		{"suspended", []rec{status(bar, "License Suspended")}, ""},
		{"renewal pending", []rec{status(bar, "Pending")}, ""},
		{"unrecognised", []rec{status(bar, "Gone Fishing")}, ""},
		{"second license still live", []rec{status(bar, "Closed"), {id: "cc:1.B", name: "Joes Bar", addr: shop, status: "Licensed"}}, ""},
		{"inspection still current", []rec{{id: "snhd:7.1", name: "Joes Bar", addr: shop, status: `"A" Grade`, start: "2026-10-30"}}, "2026-11-01"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newCity(t)
			c.night("2026-10-15", []rec{bar, other})
			got := c.night("2026-11-01", append([]rec{other}, tt.then...))
			var want []string
			if tt.want != "" {
				want = []string{"departed: Joes Bar @ " + tt.want}
			}
			check(t, "departures", lines(got.Events, engine.Departed), want...)
			if n := got.Unknown["Gone Fishing"]; (n == 1) != (tt.name == "unrecognised") {
				t.Errorf("unknown statuses = %v", got.Unknown)
			}
		})
	}
}

func TestBeforeCityPulse(t *testing.T) {
	c := newCity(t)
	got := c.night("2026-10-15", []rec{
		bar,
		status(taco, "Closed"), // over before anyone watched, and undated
		{id: "clv:3", name: "Undated Diner", addr: "5 N 4th St", status: "Active"},
		{id: "cc:6.A", name: "Never Opened", addr: "6 N 6th St", status: "Pending"},
	})
	check(t, "first night", lines(got.Events), "arrived: Joes Bar @ 2019-03-01")

	// A pending application that disappears never opened, so it cannot depart.
	got = c.night("2026-11-01", []rec{bar, status(taco, "Closed"), {id: "clv:3", name: "Undated Diner", addr: "5 N 4th St", status: "Active"}})
	check(t, "application gone", lines(got.Events, engine.Departed))
}

func TestFailedSourceCausesNothing(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	got := c.night("2026-11-01", nil, "cc")
	if got.New != 0 || got.Retracted != 0 {
		t.Errorf("new, retracted = %d, %d on a night the source failed", got.New, got.Retracted)
	}
}

func TestRetraction(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	c.night("2026-11-01", []rec{other})
	c.night("2026-11-10", []rec{other, taco})
	for i := range c.known {
		c.known[i].Reported = true
	}
	// The license was only missing: no departure, so no turnover.
	got := c.night("2026-11-20", []rec{other, taco, bar})
	check(t, "bar back", lines(got.Events, engine.Departed, engine.Turnover),
		"retracted departed: Joes Bar @ 2026-11-01", "retracted turnover: Joes Bar -> Taco Place @ 2026-11-10")
	for _, e := range got.Events {
		if e.Retracted != nil && (e.Reported || !e.Retracted.Equal(date("2026-11-20"))) {
			t.Errorf("%s: reported %v, retracted %v; want it waiting to be reported", e.ID, e.Reported, e.Retracted)
		}
	}
	// It is retracted once, and is news again if it really happens.
	got = c.night("2026-11-21", []rec{other, taco, bar})
	if got.Retracted != 0 {
		t.Errorf("retracted again: %d", got.Retracted)
	}
	got = c.night("2026-12-01", []rec{other, taco})
	check(t, "bar gone for good", lines(got.Events, engine.Departed, engine.Turnover),
		"departed: Joes Bar @ 2026-12-01", "turnover: Joes Bar -> Taco Place @ 2026-12-01")
	if got.New != 2 {
		t.Errorf("new = %d, want the departure and the turnover", got.New)
	}
}

func TestUnreportedRetractionIsSilent(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	c.night("2026-11-01", []rec{other})
	got := c.night("2026-11-02", []rec{bar, other})
	for _, e := range got.Events {
		if e.Retracted != nil && !e.Reported {
			t.Errorf("%s was never reported, so its retraction is nothing to tell", e.ID)
		}
	}
}

func TestEventsOutliveBusinessIDs(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	before := c.last.Records[0].BusinessID
	// A license with a smaller key joins the bar, which changes its business ID,
	// and it is the older of the two, which changes what the arrival is anchored on.
	older := rec{id: "cc:0.A", name: "Joes Bar", addr: shop, status: "Licensed", start: "2019-03-01"}
	got := c.night("2026-10-16", []rec{bar, other, older})
	if after := c.last.Records[0].BusinessID; after == before {
		t.Fatalf("business ID is still %s; the test needs it to change", after)
	}
	if got.New != 0 || got.Retracted != 0 {
		t.Errorf("new, retracted = %d, %d after only an ID change: %v", got.New, got.Retracted, lines(got.Events))
	}

	// The anchor itself changes: the record the arrival rests on first is now another.
	c.recs["cc:0.A"].Versions[0].Initial = true
	c.recs["cc:0.A"].Versions[0].Start = dateOrNil("2017-01-01")
	got = c.run(date("2026-10-17"))
	check(t, "earlier license found", lines(got.Events), "arrived: Elsewhere @ 2018-01-01", "arrived: Joes Bar @ 2017-01-01")
	if got.New != 0 || got.Retracted != 0 {
		t.Errorf("new, retracted = %d, %d; want the same arrival, corrected", got.New, got.Retracted)
	}
}

func TestMergedBusinesses(t *testing.T) {
	c := newCity(t)
	sports := rec{id: "cc:2.A", name: "Sports Bar", addr: shop, status: "Licensed", start: "2020-01-01"}
	c.night("2026-10-15", []rec{bar, sports, other})
	// Matching improves (here, the agency fixes the name) and the two are one.
	got := c.night("2026-10-16", []rec{bar, with(sports, func(r *rec) { r.name = "Joes Bar" }), other})
	check(t, "merged", lines(got.Events), "arrived: Elsewhere @ 2018-01-01", "arrived: Joes Bar @ 2019-03-01",
		"retracted arrived: Sports Bar @ 2020-01-01")
	if got.New != 0 {
		t.Errorf("new = %d, want none: the surviving arrival is the same event", got.New)
	}
}

func TestWorkAndBuildOut(t *testing.T) {
	permit := rec{id: "permit:1", addr: shop, status: "Issued", start: "2026-11-10"}
	t.Run("after a departure", func(t *testing.T) {
		c := newCity(t)
		c.night("2026-10-15", []rec{bar, other, {id: "permit:0", addr: "1 E 1st St", status: "Closed"}})
		c.night("2026-11-01", []rec{other})
		got := c.night("2026-11-12", []rec{other, permit})
		check(t, "issued", lines(got.Events, engine.WorkStarted, engine.WorkFinished, engine.BuildOut),
			"build-out:  @ 2026-11-10", "work started:  @ 2026-11-10")
		got = c.night("2026-12-12", []rec{other, status(permit, "Closed"), taco})
		check(t, "closed, tenant known", lines(got.Events, engine.WorkStarted, engine.WorkFinished, engine.BuildOut),
			"build-out: Taco Place @ 2026-11-10", "work finished:  @ 2026-12-12", "work started:  @ 2026-11-10")
	})
	for _, tt := range []struct {
		name   string
		shop   []rec
		permit rec
		want   bool
	}{
		{"an existing business remodels", []rec{bar}, permit, false},
		{"near an old arrival", []rec{bar}, with(permit, func(r *rec) { r.start = "2019-06-01" }), true},
		{"before anyone watched", nil, with(permit, func(r *rec) { r.start = "2019-06-01" }), false},
		{"the building's units are let", []rec{with(bar, func(r *rec) { r.addr = shop + " Ste 5" })}, permit, false},
		{"never licensed, like an apartment", nil, permit, false},
		{"once licensed", []rec{status(bar, "Closed")}, permit, true},
		{"not issued yet", nil, with(permit, func(r *rec) { r.status, r.start = "Accepted", "" }), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newCity(t)
			c.night("2026-10-15", append([]rec{other}, tt.shop...))
			got := lines(c.night("2026-11-12", append([]rec{other, tt.permit}, tt.shop...)).Events, engine.BuildOut)
			if (len(got) == 1) != tt.want {
				t.Errorf("build-outs = %v, want one: %v", got, tt.want)
			}
		})
	}
}

func TestWhenWorkFinished(t *testing.T) {
	permit := rec{id: "permit:1", addr: shop, status: "Closed", start: "2010-03-11", end: "2010-11-01"}
	undated := with(permit, func(r *rec) { r.end = "" })
	elsewhere := rec{id: "permit:0", addr: "1 E 1st St", status: "Accepted"}
	c := newCity(t)
	c.night("2026-10-15", []rec{elsewhere, permit})
	// The City's archive dates a permit's completion; its current feed does not.
	got := c.night("2026-11-01", []rec{elsewhere, undated})
	check(t, "date dropped", lines(got.Events, engine.WorkFinished), "work finished:  @ 2010-11-01")
	if got.New != 0 || got.Retracted != 0 {
		t.Errorf("new, retracted = %d, %d; want nothing to change", got.New, got.Retracted)
	}
	// An old closed permit the feed only now includes did not finish tonight.
	got = c.night("2026-11-02", []rec{elsewhere, undated, with(undated, func(r *rec) { r.id = "permit:2" })})
	check(t, "feed widened", lines(got.Events, engine.WorkFinished), "work finished:  @ 2010-11-01")
}

func TestGrades(t *testing.T) {
	visit := func(id, on, result string) rec {
		return rec{id: id, name: "Joes Bar", addr: shop, status: result, start: on}
	}
	c := newCity(t)
	got := c.night("2026-10-15", []rec{
		visit("snhd:kitchen.1", "2024-01-01", `"A" Grade`),
		visit("snhd:kitchen.2", "2024-06-01", `"B" Downgrade`),
		visit("snhd:bar.1", "2024-06-02", `"A" Grade`), // another health permit: no recovery
		visit("snhd:kitchen.3", "2024-06-10", `"C" Downgrade`),
		visit("snhd:kitchen.4", "2024-06-12", "Compliant"), // not a letter grade
		visit("snhd:kitchen.5", "2024-06-20", `"A" Grade`),
		visit("snhd:kitchen.6", "2025-01-01", `"A" Grade`),
	})
	check(t, "grades", lines(got.Events), "downgraded: Joes Bar @ 2024-06-01", "downgraded: Joes Bar @ 2024-06-10",
		"recovered: Joes Bar @ 2024-06-20")
}

func TestSameInputSameEvents(t *testing.T) {
	c := newCity(t)
	c.night("2026-10-15", []rec{bar, other})
	c.night("2026-11-01", []rec{other, {id: "permit:1", addr: shop, status: "Issued", start: "2026-10-30"}})
	c.night("2026-11-10", []rec{other, taco, {id: "permit:1", addr: shop, status: "Issued", start: "2026-10-30"}})
	want := engine.Run(c.last)
	for range 20 {
		if got := engine.Run(c.last); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	// Running the same night again changes nothing.
	if again := c.run(date("2026-11-10")); again.New != 0 || again.Retracted != 0 {
		t.Errorf("rerun: new, retracted = %d, %d", again.New, again.Retracted)
	}
}
