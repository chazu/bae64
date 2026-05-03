-- bae64 per-app SQLite schema. Each app owns one database; bae64d is the
-- only writer. The outbox is the durable queue of events to ship to
-- bae64-server. App-specific tables live alongside but are managed by the
-- app via /sql endpoints (M3).

CREATE TABLE IF NOT EXISTS outbox (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    app_id      TEXT NOT NULL,
    kind        TEXT NOT NULL,        -- "event" today; "blob_ref" later
    payload     BLOB NOT NULL,         -- arbitrary JSON
    created_at  INTEGER NOT NULL,      -- unix nanos
    shipped_at  INTEGER                -- nullable; null = not yet shipped
);

CREATE INDEX IF NOT EXISTS outbox_unshipped
    ON outbox (id) WHERE shipped_at IS NULL;

-- meta is a single-row k/v table for app-internal config (schema version,
-- last-known mothership time, etc.). Schema rev intentionally lives here
-- rather than PRAGMA user_version so apps can keep their own counters.
CREATE TABLE IF NOT EXISTS meta (
    key   TEXT PRIMARY KEY,
    value TEXT
);
