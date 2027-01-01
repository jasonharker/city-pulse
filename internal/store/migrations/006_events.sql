-- What the engine worked out. Derived, and replaced wholesale on every run like
-- places and businesses; known, retracted and reported carry over from the run before.
CREATE TABLE events (
    id        text    PRIMARY KEY, -- kind and the records that identify it; never a business id
    kind      text    NOT NULL,
    place_id  text    NOT NULL, -- '' for a business with no usable address
    address   text    NOT NULL,
    business  text    NOT NULL,
    newcomer  text    NOT NULL,
    records   text[]  NOT NULL, -- source/record_id, the identifying ones first
    parts     text[]  NOT NULL, -- events it rests on
    happened  date    NOT NULL,
    known     date    NOT NULL,
    retracted date,
    reported  boolean NOT NULL
);
CREATE INDEX events_place_idx ON events (place_id);

-- The night each kind was first worked out. Its events known that night are
-- history, reported as a count.
CREATE TABLE event_kinds (
    kind  text PRIMARY KEY,
    since date NOT NULL
);
