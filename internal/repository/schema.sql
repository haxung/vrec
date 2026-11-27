CREATE TABLE IF NOT EXISTS orders (
    id              INTEGER PRIMARY KEY,
    order_no        TEXT NOT NULL UNIQUE,
    status          TEXT DEFAULT 'pending',
    deleted_at      TIMESTAMP,
    task_id         TEXT,
    callback_url    TEXT,

    original_url    TEXT,
    source          TEXT,

    audio_duration  BIGINT,
    audio_format   TEXT,
    sample_rate     BIGINT,
    channels        INT,
    bit_rate        BIGINT,
    codec           TEXT,

    s3_key          TEXT,
    s3_url          TEXT,
    s3_expires_at   TIMESTAMP,

    need_subtitle   BOOLEAN DEFAULT FALSE,
    need_meeting_note BOOLEAN DEFAULT FALSE,

    created_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now')),
    updated_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now'))
);

-- Result S3 keys are deprecated and retained for legacy reads.
CREATE TABLE IF NOT EXISTS transcription_results (
    id              INTEGER PRIMARY KEY,
    order_no        TEXT NOT NULL REFERENCES orders(order_no),
    result_s3_key   TEXT,
    result_text     TEXT,
    subtitle_s3_key TEXT,
    subtitle_text   TEXT,
    created_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now')),
    updated_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now'))
);

CREATE TABLE IF NOT EXISTS meeting_summaries (
    id              INTEGER PRIMARY KEY,
    order_no        TEXT NOT NULL REFERENCES orders(order_no),
    summary_s3_key  TEXT,
    summary_text    TEXT,
    created_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now')),
    updated_at      TIMESTAMP NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_orders_status ON orders(status);
CREATE INDEX IF NOT EXISTS idx_orders_created_at ON orders(created_at, order_no);
CREATE INDEX IF NOT EXISTS idx_transcription_results_order_no ON transcription_results(order_no);
CREATE INDEX IF NOT EXISTS idx_meeting_summaries_order_no ON meeting_summaries(order_no);

CREATE TRIGGER IF NOT EXISTS update_orders_updated_at
AFTER UPDATE ON orders
FOR EACH ROW WHEN NEW.updated_at = OLD.updated_at
BEGIN
    UPDATE orders SET updated_at = strftime('%Y-%m-%d %H:%M:%f', 'now') WHERE id = NEW.id;
END;

CREATE TRIGGER IF NOT EXISTS update_transcription_results_updated_at
AFTER UPDATE ON transcription_results
FOR EACH ROW WHEN NEW.updated_at = OLD.updated_at
BEGIN
    UPDATE transcription_results SET updated_at = strftime('%Y-%m-%d %H:%M:%f', 'now') WHERE id = NEW.id;
END;

CREATE TRIGGER IF NOT EXISTS update_meeting_summaries_updated_at
AFTER UPDATE ON meeting_summaries
FOR EACH ROW WHEN NEW.updated_at = OLD.updated_at
BEGIN
    UPDATE meeting_summaries SET updated_at = strftime('%Y-%m-%d %H:%M:%f', 'now') WHERE id = NEW.id;
END;

CREATE TABLE IF NOT EXISTS accounts (
    id INTEGER PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash BLOB NOT NULL
);

CREATE TABLE IF NOT EXISTS account_sessions (
    token_hash BLOB PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS direct_uploads (
    id         TEXT PRIMARY KEY,
    owner_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    filename   TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    expires_at TIMESTAMP NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_direct_uploads_expiry ON direct_uploads(expires_at);

CREATE INDEX IF NOT EXISTS idx_sessions_account ON account_sessions(account_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expiry ON account_sessions(expires_at);

CREATE TABLE IF NOT EXISTS artifact_jobs (
    order_no    TEXT NOT NULL REFERENCES orders(order_no),
    kind        TEXT NOT NULL CHECK (kind IN ('subtitles', 'meeting_notes')),
    status      TEXT NOT NULL CHECK (status IN ('queued', 'processing', 'success', 'failed')),
    queued_at   INTEGER NOT NULL,
    lease_until INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (order_no, kind)
);

CREATE INDEX IF NOT EXISTS idx_artifact_jobs_queue ON artifact_jobs(kind, status, queued_at);
