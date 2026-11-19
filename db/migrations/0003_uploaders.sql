-- Uploads are made with a Bestdori account: each level records the account
-- that uploaded it, and accounts can be barred from uploading. Levels
-- uploaded before accounts have an empty uploader.
ALTER TABLE levels ADD COLUMN uploader text NOT NULL DEFAULT '';

CREATE INDEX levels_uploader ON levels (uploader, created_at DESC);

-- Bestdori accounts that may not upload.
CREATE TABLE banned_uploaders (
    -- the Bestdori username
    username  text PRIMARY KEY,
    reason    text NOT NULL DEFAULT '',
    banned_at timestamptz NOT NULL DEFAULT now()
);
