package report

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jasonharker/city-pulse/internal/engine"
)

func TestMessage(t *testing.T) {
	on := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	turnover := engine.Event{Kind: engine.Turnover, Business: "Joe*s_Bar", Newcomer: "Tacos", Address: "100 S Main St", Happened: on}
	arrived := engine.Event{Kind: engine.Arrived, Business: "Tacos", Address: "100 S Main St", Happened: on}
	gone := turnover
	gone.Retracted = &on

	if got := Message(nil, nil, on); got != "" {
		t.Errorf("nothing to tell, but got %q", got)
	}
	want := "**city-pulse, December 1, 2026**\n" +
		"**Turnover** Joe\\*s\\_Bar → Tacos · 100 S Main St · Dec 1, 2026\n" +
		"**Retracted: turnover** Joe\\*s\\_Bar → Tacos · 100 S Main St · Dec 1, 2026\n" +
		"**Arrived** Tacos · 100 S Main St · Dec 1, 2026\n"
	if got := Message([]engine.Event{arrived, gone, turnover}, nil, on); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	var busy []engine.Event
	for range 300 {
		busy = append(busy, arrived, turnover)
	}
	got := Message(busy, map[engine.Kind]int{engine.Recovered: 7}, on)
	if n := utf8.RuneCountInString(got); n > maxMessage {
		t.Errorf("%d characters, over Discord's %d", n, maxMessage)
	}
	listed := strings.Count(got, "**Turnover**")
	if listed == 0 || strings.Contains(got, "**Arrived**") || !strings.Contains(got, "300 arrived") ||
		!strings.Contains(got, "Worked out for the first time: 7 recovered.") {
		t.Errorf("busy night:\n%s", got)
	}
}
