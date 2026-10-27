-- What the launcher did to keep the server up to date: releases found,
-- installed, refused and rolled back, and devserver crashes.
CREATE TABLE update_events (
    id           bigserial PRIMARY KEY,
    at           timestamptz NOT NULL DEFAULT now(),
    -- server, engine, skin, effect, particle, background
    component    text NOT NULL,
    -- available, install, refuse, switch, rollback, crash, restart
    action       text NOT NULL,
    from_version text NOT NULL DEFAULT '',
    to_version   text NOT NULL DEFAULT '',
    ok           boolean NOT NULL,
    message      text NOT NULL DEFAULT ''
);

CREATE INDEX update_events_at ON update_events (at DESC);
