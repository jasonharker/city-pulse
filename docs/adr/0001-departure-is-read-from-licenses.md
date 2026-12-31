# Departure is read from licenses, not from the site's closed flag

The site marks a business closed only when every one of its records has a closed status or an end date. Inspections never get either, and withdrawal is ignored, so a business can look open long after it is gone: on December 29, 2026, 267 Clark County licenses were withdrawn, 91 of them still "Licensed". The engine therefore uses its own definition: a business has departed when it once held a granted license at a place and none of its licenses there is still live. The site's flag stays as it is, so the two can disagree about the same business.

## Consequences

- A business known only from inspections or permits never departs, so the engine misses that turnover. Accepted for v1.
- A license that reappears cancels the departure. No waiting period is needed, because a departure alone never raises an alert.
