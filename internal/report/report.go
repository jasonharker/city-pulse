// Package report tells the owner what the engine worked out: one Discord
// message a night, and one place's story on request.
package report

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jasonharker/city-pulse/internal/engine"
)

// maxMessage is Discord's limit on a message, in characters.
const maxMessage = 2000

// tally counts events by kind.
type tally map[engine.Kind]int

func (t tally) String() string {
	var parts []string
	for _, k := range engine.Kinds {
		if t[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", t[k], k))
		}
	}
	return strings.Join(parts, ", ")
}

// Message writes the nightly report. Turnovers and build-outs come first and
// are listed for as long as they fit; the rest are listed only if everything
// fits, and counted otherwise. It is "" when there is nothing to tell.
func Message(news []engine.Event, history map[engine.Kind]int, on time.Time) string {
	if len(news) == 0 && len(history) == 0 {
		return ""
	}
	head := "**city-pulse, " + on.Format("January 2, 2006") + "**\n"
	if len(history) > 0 {
		head += "Worked out for the first time: " + tally(history).String() + ".\n"
	}
	news = slices.Clone(news)
	slices.SortStableFunc(news, func(a, b engine.Event) int { return cmp.Compare(rank(a), rank(b)) })

	all := head
	for _, e := range news {
		all += line(e)
		if utf8.RuneCountInString(all) > maxMessage {
			return shortened(head, news)
		}
	}
	return all
}

// rank puts turnovers and build-outs first, then retracted ones, then the
// rest the same way; within each, by kind.
func rank(e engine.Event) int {
	group := 0
	if !telling(e) {
		group = 2
	}
	if e.Retracted != nil {
		group++
	}
	return group*len(engine.Kinds) + slices.Index(engine.Kinds, e.Kind)
}

func telling(e engine.Event) bool { return e.Kind == engine.Turnover || e.Kind == engine.BuildOut }

// shortened lists what fits of the telling events and counts everything else.
func shortened(head string, news []engine.Event) string {
	const room = 400 // for the counts
	msg := head
	known, retracted := tally{}, tally{}
	full := false
	for _, e := range news {
		if telling(e) && !full {
			if l := line(e); utf8.RuneCountInString(msg+l) <= maxMessage-room {
				msg += l
				continue
			}
			full = true
		}
		if e.Retracted != nil {
			retracted[e.Kind]++
		} else {
			known[e.Kind]++
		}
	}
	if len(known) > 0 {
		msg += "Not listed: " + known.String() + ".\n"
	}
	if len(retracted) > 0 {
		msg += "Retracted, not listed: " + retracted.String() + ".\n"
	}
	return msg
}

func line(e engine.Event) string {
	s := "**" + title(e.Kind) + "** "
	if e.Retracted != nil {
		s = "**Retracted: " + string(e.Kind) + "** "
	}
	// A permit has no business, and some businesses have no usable address.
	var parts []string
	for _, p := range []string{who(e, escape), escape(e.Address), e.Happened.Format("Jan 2, 2006")} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return s + strings.Join(parts, " · ") + "\n"
}

func who(e engine.Event, show func(string) string) string {
	if e.Kind == engine.Turnover {
		return show(e.Business) + " → " + show(e.Newcomer)
	}
	return show(e.Business)
}

func title(k engine.Kind) string { return strings.ToUpper(string(k[:1])) + string(k[1:]) }

var markdown = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `_`, `\_`, `~`, `\~`, "`", "\\`", `|`, `\|`,
	`>`, `\>`, `[`, `\[`, `<`, `\<`, "\n", " ", "\r", " ")

// escape keeps a published name from being read as Discord markup.
func escape(s string) string { return markdown.Replace(s) }

// Send posts a message to a Discord webhook. The address is a secret, so no
// error names it.
func Send(ctx context.Context, c *http.Client, webhook, msg string) error {
	body, err := json.Marshal(map[string]any{
		"content": msg,
		// Names are published by strangers; none of them may ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return errors.New("discord: the webhook address is not a valid URL")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("discord: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		why, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("discord: HTTP %d: %s", res.StatusCode, why)
	}
	return nil
}

// Story writes every event at a place, oldest first, with what each rests on.
func Story(address string, events []engine.Event) string {
	var b strings.Builder
	fmt.Fprintln(&b, address)
	if len(events) == 0 {
		fmt.Fprintln(&b, "  Nothing worked out here.")
	}
	plain := func(s string) string { return s }
	for _, e := range events {
		what := strings.TrimSpace(fmt.Sprintf("%-13s  %s", title(e.Kind), who(e, plain)))
		fmt.Fprintf(&b, "\n%s  %s\n", e.Happened.Format(time.DateOnly), what)
		fmt.Fprintf(&b, "            known %s, from %s\n", e.Known.Format(time.DateOnly), strings.Join(e.Records, ", "))
	}
	return b.String()
}
