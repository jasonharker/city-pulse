// Command citypulse ingests Las Vegas civic data.
//
//	citypulse migrate
//	citypulse ingest [-only snhd,ccbiz]
//	citypulse resolve
//	citypulse serve [-addr :8080]
//	citypulse events     (work out what happened, from the last resolve)
//	citypulse report     (tell the owner what is new; prints it without a webhook)
//	citypulse story ADDRESS
//	citypulse nightly    (ingest, resolve even if a source failed, events, report)
//
// DATABASE_URL must be a postgres:// URL. DISCORD_WEBHOOK_URL is where report sends.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jasonharker/city-pulse/internal/engine"
	"github.com/jasonharker/city-pulse/internal/ingest"
	"github.com/jasonharker/city-pulse/internal/report"
	"github.com/jasonharker/city-pulse/internal/resolve"
	"github.com/jasonharker/city-pulse/internal/source"
	"github.com/jasonharker/city-pulse/internal/source/ccbiz"
	"github.com/jasonharker/city-pulse/internal/source/clvlicense"
	"github.com/jasonharker/city-pulse/internal/source/clvpermit"
	"github.com/jasonharker/city-pulse/internal/source/snhd"
	"github.com/jasonharker/city-pulse/internal/store"
	"github.com/jasonharker/city-pulse/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: citypulse migrate | ingest [-only a,b] | resolve | serve [-addr :8080] | events | report | story ADDRESS | nightly")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "migrate":
		err = withStore(ctx, func(_ *store.Store) error { return nil })
	case "ingest":
		err = runIngest(ctx, os.Args[2:], log)
	case "resolve":
		err = withStore(ctx, func(st *store.Store) error { return runResolve(ctx, st, log) })
	case "serve":
		err = runServe(ctx, os.Args[2:], log)
	case "nightly":
		err = errors.Join(runIngest(ctx, nil, log),
			withStore(ctx, func(st *store.Store) error { return afterIngest(ctx, st, log) }))
	case "events":
		err = withStore(ctx, func(st *store.Store) error { return runEvents(ctx, st, time.Now(), log) })
	case "report":
		err = withStore(ctx, func(st *store.Store) error { return runReport(ctx, st, time.Now(), log) })
	case "story":
		err = withStore(ctx, func(st *store.Store) error {
			return runStory(ctx, st, strings.Join(os.Args[2:], " "), os.Stdout)
		})
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Error("citypulse failed", "cmd", os.Args[1], "err", err)
		os.Exit(1)
	}
}

// withStore opens and migrates the database, then runs fn.
func withStore(ctx context.Context, fn func(*store.Store) error) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return fn(st)
}

func runIngest(ctx context.Context, args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	only := fs.String("only", "", "comma-separated source names (default: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c := &http.Client{Timeout: 2 * time.Minute}
	all := []source.Source{snhd.New(c), ccbiz.New(c), clvlicense.New(c), clvpermit.New(c)}
	sources := all
	if *only != "" {
		names := strings.Split(*only, ",")
		sources = slices.DeleteFunc(slices.Clone(all), func(s source.Source) bool { return !slices.Contains(names, s.Name()) })
		if len(sources) != len(names) {
			return fmt.Errorf("-only %q: unknown source name", *only)
		}
	}
	return withStore(ctx, func(st *store.Store) error { return ingest.Run(ctx, st, sources, log) })
}

func runServe(ctx context.Context, args []string, log *slog.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", ":8080", "listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return withStore(ctx, func(st *store.Store) error {
		srv := &http.Server{Addr: *addr, Handler: web.Handler(st, log),
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
			WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		go func() {
			<-ctx.Done()
			shut, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := srv.Shutdown(shut); err != nil {
				log.Error("shutdown", "err", err)
			}
		}()
		log.Info("serve", "addr", *addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
}

func runResolve(ctx context.Context, st *store.Store, log *slog.Logger) error {
	start := time.Now()
	obs, err := st.CurrentObservations(ctx)
	if err != nil {
		return fmt.Errorf("resolve: load: %w", err)
	}
	r := resolve.Build(obs)
	for _, s := range r.Stages {
		log.Info("resolve stage", "stage", s.Name, "took", s.Took.Round(time.Millisecond))
	}
	if err := st.ReplaceResolved(ctx, r); err != nil {
		return fmt.Errorf("resolve: write: %w", err)
	}
	log.Info("resolve", "observations", len(obs), "places", len(r.Places),
		"businesses", len(r.Businesses), "took", time.Since(start).Round(time.Second))
	return nil
}

// afterIngest is the rest of the nightly run. Each step reads what the one
// before it stored, so the first failure stops it.
func afterIngest(ctx context.Context, st *store.Store, log *slog.Logger) error {
	if err := runResolve(ctx, st, log); err != nil {
		return err
	}
	debug.FreeOSMemory() // resolve's working data is garbage now, and the engine needs the room
	now := time.Now()
	if err := runEvents(ctx, st, now, log); err != nil {
		return err
	}
	return runReport(ctx, st, now, log)
}

func runEvents(ctx context.Context, st *store.Store, tonight time.Time, log *slog.Logger) error {
	start := time.Now()
	in, err := st.EngineInput(ctx, tonight)
	if err != nil {
		return fmt.Errorf("events: load: %w", err)
	}
	r := engine.Run(in)
	for status, n := range r.Unknown {
		log.Warn("license status not recognised", "status", status, "seen", n)
	}
	if err := st.ReplaceEvents(ctx, r.Events, tonight); err != nil {
		return fmt.Errorf("events: write: %w", err)
	}
	log.Info("events", "records", len(in.Records), "events", len(r.Events), "new", r.New,
		"retracted", r.Retracted, "took", time.Since(start).Round(time.Second))
	return nil
}

func runReport(ctx context.Context, st *store.Store, now time.Time, log *slog.Logger) error {
	news, history, err := st.Unreported(ctx)
	if err != nil {
		return fmt.Errorf("report: %w", err)
	}
	msg := report.Message(news, history, now)
	if msg == "" {
		log.Info("report: nothing new")
		return nil
	}
	webhook := os.Getenv("DISCORD_WEBHOOK_URL")
	if webhook == "" {
		// Not marked as reported: the owner may never have seen this output.
		fmt.Print(msg)
		return nil
	}
	if err := report.Send(ctx, &http.Client{Timeout: 30 * time.Second}, webhook, msg); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	log.Info("report sent", "events", len(news))
	return st.MarkReported(ctx)
}

func runStory(ctx context.Context, st *store.Store, where string, w io.Writer) error {
	places, err := st.PlacesAt(ctx, where)
	if err != nil {
		return fmt.Errorf("story: %w", err)
	}
	switch len(places) {
	case 0:
		return fmt.Errorf("story: no place at %q", where)
	case 1:
		events, err := st.Story(ctx, places[0].ID)
		if err != nil {
			return fmt.Errorf("story: %w", err)
		}
		_, err = io.WriteString(w, report.Story(places[0].Address, events))
		return err
	}
	fmt.Fprintf(w, "%q could be any of these. Ask again with one of the IDs, in quotes:\n", where)
	for _, p := range places {
		fmt.Fprintf(w, "  %-36s %s\n", p.ID, p.Address)
	}
	return nil
}
