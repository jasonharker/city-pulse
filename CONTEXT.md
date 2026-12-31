# city-pulse

A history of Las Vegas places, merged from public agency records, and an engine that watches that history for its owner.

## Language

### Records

**Source**:
One agency dataset, fetched whole every night.

**Record**:
One entry in a source, such as a license, a permit or an inspection, under the ID the agency gave it.

**Observation**:
One immutable version of a record, as published on the night it was first seen.
_Avoid_: snapshot, revision

**Change**:
Something a nightly run noticed about a single record: it is new, updated or withdrawn. A source's initial load is not a change.

**Withdrawn**:
Said of a record its source stopped publishing. It describes the record, not the business: a license can be withdrawn while its last published status is still "Licensed".
_Avoid_: deleted, closed

### Places and businesses

**Place**:
One physical location, identified by its address. It hosts many businesses over time.
_Avoid_: address, site, property

**Business**:
One named operator at one place over a span of time. The same company at two addresses is two businesses.
_Avoid_: company, operator

**Succession**:
The businesses a place has hosted, in order. It looks back over the whole history.

**Turnover**:
One business leaving a place and a different one applying for a license there within 180 days. The first watch looks for this.
_Avoid_: succession, for a single handover

### Watching

**Watch**:
A standing description of something the owner wants to know about when it happens in the history.
_Avoid_: rule (already means why a record was linked to its place or business), subscription

**Alert**:
A message sent to the owner on Discord because a watch was met.
_Avoid_: notification; "alert" alone for `CityPulseSourceStale`, which is monitoring of city-pulse itself
