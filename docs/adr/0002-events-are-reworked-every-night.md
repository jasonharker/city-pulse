# Events are reworked from all records every night

Records change their story: a withdrawn license can reappear, and better address or name matching can merge two businesses that looked separate. The engine therefore works out every event again from all the records each night and replaces what it had, as resolve already does for places and businesses. The alternative was a permanent log, where each event is written once and never changed. It is simpler to build on and keeps an exact account of what was known when, but it keeps its mistakes, and a better rule would only help from that day on.

## Consequences

- The history can change: a turnover seen last month may be gone today.
- Each event carries the date it happened and the date the engine first knew of it, so working out old history is not mistaken for news.
- Each night's events are compared with the night before, to tell which are new and which were retracted.
- That comparison needs events to keep their identity across rebuilds, and business IDs can change when matching improves. An event's identity cannot rest on the business ID alone.
