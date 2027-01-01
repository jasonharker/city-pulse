# city-pulse

A history of Las Vegas places, merged from public agency records, and an engine that works out from those records what happened at each place.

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

### What happened

**Engine**:
The part of city-pulse that turns records into events, for every place and business, and keeps them up to date every night. The nightly report is a user of the engine, not part of it. The public site does not show events.

**Event**:
Something the engine has worked out happened at a place or to a business. It rests on one or more records, or on other events, and can always name them.
_Avoid_: change, which is about a single record and carries no interpretation

**Happened / known**:
The two dates of an event: when it happened, and the night the engine first worked it out. An arrival in 2019 can become known in 2026.

**Retracted**:
Said of an event the engine had worked out before and no longer does, because the records or the matching changed.
_Avoid_: withdrawn, which is about records

**Live license**:
A granted license that has not been withdrawn, reached its end date, or been given a closed or revoked status. A delinquent license is still live; a City license in collections is not. One that never got past pending was never granted.

**Departed**:
Said of a business that once held a granted license at a place and has no live license there now. Permits and inspections play no part. A business that had already departed in the initial load has no departure event, because nothing says when it left.
_Avoid_: closed, which is the site's label and follows a different test

**Vacant**:
Said of a place that has been licensed before and where no business holds a live license now. A home or apartment that never was is not vacant. A building recorded without a unit number is vacant only if none of its units has a live license either. Vacancy describes the licenses, not whether anyone is physically there.
_Avoid_: empty, closed

**Arrived**:
Said of a business on the night any of its licenses at a place is first seen, whether pending or already granted. For a license that was already in its source's initial load, the license's start date is used instead; if it has none, there is no arrival event. A denied application is not an arrival.
_Avoid_: applied, opened

**Turnover**:
One business departing from a place and a different one arriving there within 180 days of each other, in either order, with the place otherwise vacant. Two names that look like one business renamed are not different businesses. It happens on the later of the two dates. A departure from a place that other businesses still share is not a turnover.
_Avoid_: succession, for a single handover

**Work started**:
A commercial building permit being issued at a place. Residential permits are not events.
_Avoid_: remodel, construction

**Work finished**:
A commercial building permit being closed at a place. An expired or cancelled permit is not finished work. A permit first seen already closed, with no completion date, gives no event.

**Build-out**:
Work starting at a place that is vacant, or within 180 days of an arrival there.
_Avoid_: remodel, which could also be an existing business improving its own space

**Downgraded**:
A business being given a B or C grade by a health inspection.
_Avoid_: failed

**Recovered**:
A downgraded business getting an A grade again on the same health permit. A restaurant can hold several, and an A for the bar does not undo a B for the kitchen.

### Telling the owner

**Nightly report**:
The one Discord message a night listing the events that became known and the events that were retracted. Events that happened more than 180 days before they became known are history, and only counted. Nothing is sent on a night with neither.
_Avoid_: alert, which is monitoring of city-pulse itself (`CityPulseSourceStale`)

**Story**:
Every event at one place, in the order they happened, printed on request for the owner.
_Avoid_: timeline, which on the public site lists records
