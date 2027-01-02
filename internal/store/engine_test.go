package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jasonharker/city-pulse/internal/resolve"
	"github.com/jasonharker/city-pulse/internal/source"
	"github.com/jasonharker/city-pulse/internal/store/storetest"
)

func TestEngineInput(t *testing.T) {
	st, _ := storetest.New(t)
	ctx := context.Background()
	permit := func(id, category, layer, status string) source.Observation {
		o := obs(t, id, map[string]any{"_layer": layer, "s": status})
		o.Kind, o.Category, o.Status = "permit", category, status
		return o
	}
	license := obs(t, "L", map[string]any{"s": "Active"})
	license.Status = "Active"
	for _, night := range [][]source.Observation{
		{permit("P", "Com TI", "archive", "Issued"), permit("Q", "Com TI", "current", "Issued"), permit("R", "Res Patio", "current", "Issued"), license},
		{permit("P", "Com TI", "current", "Closed"), permit("Q", "Com TI", "current", "Closed")}, // P changed feeds; Q closed; L is gone
	} {
		run(t, st, night)
	}
	cur, err := st.CurrentObservations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceResolved(ctx, resolve.Build(cur)); err != nil {
		t.Fatal(err)
	}
	in, err := st.EngineInput(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Records) != 3 || in.Records[0].ID != "L" || in.Records[1].ID != "P" || in.Records[2].ID != "Q" {
		t.Fatalf("records = %+v; want the license and the commercial permits", in.Records)
	}
	l, p, q := in.Records[0], in.Records[1], in.Records[2]
	if l.Withdrawn == nil || l.PlaceID == "" || l.Business != "Joe's" || in.Loaded["test"].IsZero() {
		t.Errorf("license = %+v, loaded %v", l, in.Loaded)
	}
	if !p.Versions[1].Initial {
		t.Error("P moved between feeds, so its closing was not seen to happen")
	}
	if len(q.Versions) != 2 || q.Versions[1].Initial || q.Versions[1].Status != "Closed" {
		t.Errorf("Q = %+v; want its closing seen on the second night", q.Versions)
	}
}
