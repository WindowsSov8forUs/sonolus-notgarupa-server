-- Levels uploaded from GarupaEditor to the NotGarupa! server. Each level's
-- files are in its own directory data/uploads/<id>/: chart.json (the uploaded
-- Garupa JSON), the song (bgm_file), the cover (cover_file), the optional
-- preview clip (preview_file), the optional custom background
-- (illust_background_file with its background data and configuration) and
-- level.json.gz (the converted level data); the hash columns hold their
-- SHA-1, which the Sonolus app caches by.
CREATE TABLE levels (
    -- the level's name and the id GarupaEditor shows after the upload
    id          text PRIMARY KEY,
    title       text NOT NULL,
    artists     text NOT NULL,
    author      text NOT NULL,
    description text NOT NULL DEFAULT '',
    tags        text[] NOT NULL DEFAULT '{}',
    rating      integer NOT NULL,
    -- easy, normal, hard, expert, special, or '' when not given
    difficulty  text NOT NULL DEFAULT '',
    -- a full-length song: the engine halves the Miss / Bad life damage
    full_length boolean NOT NULL DEFAULT false,
    -- left out of the lists; found by its id
    hidden      boolean NOT NULL DEFAULT false,
    -- published (listed and playable), pending (waiting for a review),
    -- rejected, removed
    status      text NOT NULL,
    chart       text NOT NULL,
    bgm         text NOT NULL,
    cover       text NOT NULL,
    data        text NOT NULL,
    -- the file names of the song and the cover (bgm.mp3, cover.png, …)
    bgm_file    text NOT NULL,
    cover_file  text NOT NULL,
    -- the preview clip's SHA-1 and file name, or '' (the song is the preview)
    preview      text NOT NULL DEFAULT '',
    preview_file text NOT NULL DEFAULT '',
    -- the custom background (shown as the original Light mode illustration
    -- background): the image's SHA-1 and file name, and the SHA-1 of its
    -- Sonolus background data and configuration; '' without one
    illust_background               text NOT NULL DEFAULT '',
    illust_background_file          text NOT NULL DEFAULT '',
    illust_background_data          text NOT NULL DEFAULT '',
    illust_background_configuration text NOT NULL DEFAULT '',
    -- the converter version that made data; older data is converted again
    converter   text NOT NULL,
    habahiro    boolean NOT NULL,
    -- the uploading client (User-Agent)
    client      text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX levels_listed ON levels (created_at DESC) WHERE status = 'published' AND NOT hidden;

-- Every status change: the upload itself and each review or removal.
CREATE TABLE level_moderation (
    id       bigserial PRIMARY KEY,
    level_id text NOT NULL REFERENCES levels (id),
    at       timestamptz NOT NULL DEFAULT now(),
    status   text NOT NULL,
    -- upload, or who changed it
    actor    text NOT NULL,
    reason   text NOT NULL DEFAULT ''
);

CREATE INDEX level_moderation_level ON level_moderation (level_id, at DESC);
