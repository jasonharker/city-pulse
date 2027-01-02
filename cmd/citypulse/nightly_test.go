package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jasonharker/city-pulse/internal/ingest"
	"github.com/jasonharker/city-pulse/internal/source"
	"github.com/jasonharker/city-pulse/internal/store/storetest"
)

// licenses publishes rows of ID to {name, address, status, start date}.
type licenses map[string][4]string

func (licenses) Name() string { return "ccbiz" }

func (l licenses) Fetch(_ context.Context, emit func(source.Record) error) error {
	for id, v := range l {
		r, err := source.NewRecord(id, map[string]any{"v": v})
		if err != nil {
			return err
		}
		if err := emit(r); err != nil {
			return err
		}
	}
	return nil
}

func (l licenses) Parse(r source.Record) (source.Observation, error) {
	v := l[r.ID]
	return source.Observation{Kind: "license", Name: v[0], Address: v[1], Status: v[2],
		StartDate: source.Date(time.DateOnly, v[3]), BusinessKey: "cc:" + r.ID}, nil
}

// TestNightly runs whole nights: fake sources in, a Discord message and a story out.
func TestNightly(t *testing.T) {
	st, db := storetest.New(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	var got []string
	down := false
	discord := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		var m struct{ Content string }
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Error(err)
		}
		got = append(got, m.Content)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer discord.Close()
	t.Setenv("DISCORD_WEBHOOK_URL", discord.URL+"/secret-token")

	night := func(l licenses) error {
		if err := ingest.Run(ctx, st, []source.Source{l}, log); err != nil {
			t.Fatal(err)
		}
		return afterIngest(ctx, st, log)
	}
	// backdate moves everything stored so far into the past, as if days went by.
	backdate := func(days int) {
		for _, q := range []string{
			"UPDATE observations SET first_seen = first_seen - $1 * interval '1 day', withdrawn_at = withdrawn_at - $1 * interval '1 day'",
			"UPDATE events SET known = known - $1::int", "UPDATE event_kinds SET since = since - $1::int",
		} {
			if _, err := db.Exec(ctx, q, days); err != nil {
				t.Fatal(err)
			}
		}
	}

	bar := [4]string{"JOE'S BAR", "100 S Main St Ste 1", "Licensed", "2019-03-01"}
	oak := [4]string{"OAK DENTAL", "500 W Oak Ave", "Licensed", "2018-01-01"}
	taco := [4]string{"TACO PLACE", "100 S Main St Ste 1", "Pending", ""}
	if err := night(licenses{"1": bar, "2": oak}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.Contains(got[0], "history worked out: 2 arrived.") || strings.Contains(got[0], "JOE") {
		t.Fatalf("first night = %q; want only a count", got)
	}

	backdate(5)
	if err := night(licenses{"1": bar, "2": oak}); err != nil || len(got) != 1 {
		t.Fatalf("a night with nothing new: err %v, messages %q", err, got)
	}

	backdate(5)
	down = true
	err := night(licenses{"2": oak, "3": taco})
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("err = %v; want the failed delivery, without the webhook address", err)
	}
	down = false
	if err := night(licenses{"2": oak, "3": taco}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !strings.Contains(got[1], "**Turnover** JOE'S BAR → TACO PLACE · 100 S Main St Ste 1") ||
		!strings.Contains(got[1], "**Departed** JOE'S BAR") {
		t.Fatalf("messages = %q; want the undelivered turnover sent late", got)
	}
	if err := night(licenses{"2": oak, "3": taco}); err != nil || len(got) != 2 {
		t.Fatalf("a repeated night: err %v, %d messages; want nothing sent twice", err, len(got))
	}

	var story strings.Builder
	if err := runStory(ctx, st, "100 south main street #1", &story); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2019-03-01  Arrived        JOE'S BAR", "Departed       JOE'S BAR",
		"Turnover       JOE'S BAR → TACO PLACE", "from ccbiz/1, ccbiz/3"} {
		if !strings.Contains(story.String(), want) {
			t.Errorf("story lacks %q:\n%s", want, story.String())
		}
	}

	// A license that comes back takes the departure and the turnover with it.
	if err := night(licenses{"1": bar, "2": oak, "3": taco}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !strings.Contains(got[2], "**Retracted: turnover** JOE'S BAR → TACO PLACE") {
		t.Errorf("messages = %q; want the turnover taken back", got)
	}
	if err := runStory(ctx, st, "1 Nowhere Ln", io.Discard); err == nil {
		t.Error("want an error for an address with no place")
	}
}
