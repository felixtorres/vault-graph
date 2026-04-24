package graph

// SchemaVersion is bumped on breaking changes to Schema.
const SchemaVersion = 2

// Schema is the v1 DDL, applied on `init`. See PRD §4.3.
//
// WAL mode is enabled so the MCP server, CLI, and file watcher can hit the DB
// concurrently without lock contention.
const Schema = `
PRAGMA journal_mode=WAL;
PRAGMA foreign_keys=ON;

CREATE TABLE IF NOT EXISTS schema_version (
    version     INTEGER PRIMARY KEY,
    applied_at  TEXT DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS nodes (
    id            INTEGER PRIMARY KEY,
    type          TEXT NOT NULL,
    path          TEXT NOT NULL UNIQUE,
    title         TEXT,
    summary       TEXT,
    body          TEXT,
    word_count    INTEGER,
    modified_at   TEXT,
    content_hash  TEXT,
    frontmatter   TEXT,
    created_at    TEXT DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS edges (
    id            INTEGER PRIMARY KEY,
    source_id     INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    target_id     INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    type          TEXT NOT NULL,
    context       TEXT,
    section_path  TEXT,
    created_at    TEXT DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sync (
    path          TEXT PRIMARY KEY,
    mtime         INTEGER NOT NULL,
    size          INTEGER NOT NULL DEFAULT 0,
    content_hash  TEXT NOT NULL,
    indexed_at    TEXT DEFAULT CURRENT_TIMESTAMP
);

CREATE VIRTUAL TABLE IF NOT EXISTS nodes_fts USING fts5(
    title, summary, body,
    content=nodes, content_rowid=id
);

CREATE INDEX IF NOT EXISTS idx_edges_source ON edges(source_id);
CREATE INDEX IF NOT EXISTS idx_edges_target ON edges(target_id);
CREATE INDEX IF NOT EXISTS idx_edges_type ON edges(type);
CREATE INDEX IF NOT EXISTS idx_nodes_type ON nodes(type);
CREATE INDEX IF NOT EXISTS idx_nodes_path ON nodes(path);

-- Keep nodes_fts synchronized with nodes. Triggers handle the
-- "must use ACTUAL old values on update" requirement of external-content
-- FTS5 tables automatically via SQLite's OLD snapshot.
CREATE TRIGGER IF NOT EXISTS nodes_fts_ai AFTER INSERT ON nodes BEGIN
    INSERT INTO nodes_fts(rowid, title, summary, body)
    VALUES (new.id, new.title, new.summary, new.body);
END;

CREATE TRIGGER IF NOT EXISTS nodes_fts_ad AFTER DELETE ON nodes BEGIN
    INSERT INTO nodes_fts(nodes_fts, rowid, title, summary, body)
    VALUES ('delete', old.id, old.title, old.summary, old.body);
END;

CREATE TRIGGER IF NOT EXISTS nodes_fts_au AFTER UPDATE ON nodes BEGIN
    INSERT INTO nodes_fts(nodes_fts, rowid, title, summary, body)
    VALUES ('delete', old.id, old.title, old.summary, old.body);
    INSERT INTO nodes_fts(rowid, title, summary, body)
    VALUES (new.id, new.title, new.summary, new.body);
END;
`
