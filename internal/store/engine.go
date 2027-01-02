package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jasonharker/city-pulse/internal/address"
	"github.com/jasonharker/city-pulse/internal/engine"
)

// EngineInput loads what the engine reads: every stored version of each
// license, commercial permit and inspection, with the place and business
// resolve gave the record, and the events known so far. A permit's first version
// from another of its source's feeds counts as loaded, not seen to change: the
// City's archive is years behind its current feed.
func (s *Store) EngineInput(ctx context.Context, tonight time.Time) (engine.Input, error) {
	in := engine.Input{Tonight: tonight, Loaded: map[string]time.Time{}}
	rows, err := s.pool.Query(ctx, bootSQL+`, cur AS (
			SELECT o.source, o.record_id, l.place_id, p.address, l.business_id, b.name
			FROM links l JOIN observations o ON o.id = l.observation_id
			LEFT JOIN places p ON p.id = l.place_id LEFT JOIN businesses b ON b.id = l.business_id)
		SELECT o.source, o.record_id, o.kind, o.business_key, o.status, o.first_seen, o.first_run_id <= boot.id,
		       o.start_date, o.end_date, o.withdrawn_at,
		       CASE WHEN o.kind = 'permit' THEN coalesce(o.payload->>'_layer', '') ELSE '' END,
		       coalesce(cur.place_id, ''), coalesce(cur.address, ''), coalesce(cur.business_id, ''), coalesce(cur.name, '')
		FROM observations o JOIN boot ON boot.source = o.source
		JOIN cur ON cur.source = o.source AND cur.record_id = o.record_id
		WHERE o.kind IN ('license', 'inspection') OR (o.kind = 'permit' AND o.category LIKE 'Com%')
		ORDER BY o.source, o.record_id, o.first_run_id, `+statusRankSQL+`, o.id`)
	if err != nil {
		return in, err
	}
	defer rows.Close()
	same := interner{}
	var prevLayer string
	for rows.Next() {
		var r engine.Record
		var v engine.Version
		var layer string
		if err := rows.Scan(&r.Source, &r.ID, &r.Kind, &r.BusinessKey, &v.Status, &v.Seen, &v.Initial,
			&v.Start, &v.End, &r.Withdrawn, &layer, &r.PlaceID, &r.Address, &r.BusinessID, &r.Business); err != nil {
			return in, err
		}
		v.Status = same.as(v.Status)
		if v.Initial && r.Kind == "license" && v.Seen.After(in.Loaded[r.Source]) {
			in.Loaded[same.as(r.Source)] = v.Seen
		}
		if n := len(in.Records); n > 0 && in.Records[n-1].Source == r.Source && in.Records[n-1].ID == r.ID {
			last := &in.Records[n-1]
			v.Initial = v.Initial || layer != prevLayer
			prevLayer = layer
			last.Versions = append(last.Versions, v)
			last.Withdrawn = r.Withdrawn // of the newest version: an older one's is stale
			continue
		}
		for _, f := range []*string{&r.Source, &r.Kind, &r.BusinessKey, &r.PlaceID, &r.Address, &r.BusinessID, &r.Business} {
			*f = same.as(*f)
		}
		prevLayer = layer
		r.Versions = []engine.Version{v}
		in.Records = append(in.Records, r)
	}
	if err := rows.Err(); err != nil {
		return in, err
	}
	in.Known, err = s.engineEvents(ctx, "")
	return in, err
}

// interner keeps one copy of each string: a million records repeat a few
// hundred thousand places and businesses.
type interner map[string]string

func (m interner) as(s string) string {
	if t, ok := m[s]; ok {
		return t
	}
	m[s] = s
	return s
}

// engineEvents reads stored events; where is trusted SQL.
func (s *Store) engineEvents(ctx context.Context, where string, args ...any) ([]engine.Event, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, place_id, address, business, newcomer, records, parts,
		happened, known, retracted, reported FROM events `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (engine.Event, error) {
		var e engine.Event
		err := r.Scan(&e.ID, &e.Kind, &e.PlaceID, &e.Address, &e.Business, &e.Newcomer, &e.Records, &e.Parts,
			&e.Happened, &e.Known, &e.Retracted, &e.Reported)
		return e, err
	})
}

// ReplaceEvents swaps in a night's events in one transaction and notes the
// night each kind of event was first worked out.
func (s *Store) ReplaceEvents(ctx context.Context, events []engine.Event, tonight time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "TRUNCATE events"); err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"events"}, []string{"id", "kind", "place_id", "address", "business",
		"newcomer", "records", "parts", "happened", "known", "retracted", "reported"},
		pgx.CopyFromSlice(len(events), func(i int) ([]any, error) {
			e := &events[i]
			return []any{e.ID, string(e.Kind), e.PlaceID, e.Address, e.Business, e.Newcomer,
				append([]string{}, e.Records...), append([]string{}, e.Parts...),
				e.Happened, e.Known, e.Retracted, e.Reported}, nil
		}))
	if err != nil {
		return err
	}
	for _, k := range engine.Kinds {
		if _, err := tx.Exec(ctx, `INSERT INTO event_kinds (kind, since) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, string(k), tonight.UTC()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Unreported returns the events the owner has not been told of, newest first,
// and counts of those that are history: known the night their kind was first
// worked out, or long past when they became known, as when a source widens its feed.
func (s *Store) Unreported(ctx context.Context) (news []engine.Event, history map[engine.Kind]int, err error) {
	const isHistory = `(retracted IS NULL AND (known - happened > $1
		OR known = (SELECT since FROM event_kinds k WHERE k.kind = events.kind)))`
	window := int(engine.Window.Hours() / 24)
	news, err = s.engineEvents(ctx, "WHERE NOT reported AND NOT "+isHistory+" ORDER BY happened DESC, id", window)
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.pool.Query(ctx, "SELECT kind, count(*) FROM events WHERE NOT reported AND "+isHistory+" GROUP BY kind", window)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	history = map[engine.Kind]int{}
	for rows.Next() {
		var k engine.Kind
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, nil, err
		}
		history[k] = n
	}
	return news, history, rows.Err()
}

// MarkReported records that the owner has been told everything so far.
func (s *Store) MarkReported(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, "UPDATE events SET reported = true WHERE NOT reported")
	return err
}

// Story is every event at a place, in the order they happened.
func (s *Store) Story(ctx context.Context, placeID string) ([]engine.Event, error) {
	return s.engineEvents(ctx, "WHERE place_id = $1 AND retracted IS NULL ORDER BY happened, known, id", placeID)
}

// PlacesAt finds the places an address could mean, as Search does; q may also
// be a place ID. An address that names exactly one place's unit is that place.
func (s *Store) PlacesAt(ctx context.Context, q string) ([]Place, error) {
	exact, pattern := q, likeEscape(q)
	if a, err := address.Normalize(q); err == nil {
		pattern = placePattern(a)
		if a.Unit != "" {
			exact = a.Key()
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id, address, lat, lon FROM places
		WHERE id = $1 OR (id LIKE $2 AND NOT EXISTS (SELECT 1 FROM places WHERE id = $1))
		ORDER BY id LIMIT $3`, exact, pattern, maxHits)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Place])
}
