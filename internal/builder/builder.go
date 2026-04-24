// Package builder wires parser + summary + store together: walk a vault,
// parse its markdown files, resolve wikilinks, and persist the typed graph.
//
// The build runs in two passes inside a single transaction:
//  1. Upsert notes for every dirty file so all ids are known.
//  2. Reset outgoing edges per source and reinsert wikilink / tag / folder
//     edges. Stub nodes are created for unresolved wikilinks.
//
// A file is "dirty" when its (mtime, content_hash) differs from the last
// recorded sync row. Unchanged files are skipped entirely.
package builder

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/graph"
	"github.com/felixtorres/vault-graph/internal/parser"
	"github.com/felixtorres/vault-graph/internal/store"
	"github.com/felixtorres/vault-graph/internal/summary"
)

// BuildResult is a short tally returned by Build for the CLI to print.
type BuildResult struct {
	NotesIndexed   int
	NotesRemoved   int // pure deletes — path vanished from the vault
	NotesRenamed   int // old path gone, content hash matched a new path
	EdgesInserted  int
	TagsCreated    int
	StubsCreated   int
	AmbiguousCount int
	Skipped        int
	Duration       time.Duration
}

// dirtyFile is a file whose (mtime, hash) differs from the stored sync row,
// or which has no sync row yet. Pre-read so the parse phase doesn't touch
// disk again.
type dirtyFile struct {
	rel     string
	info    os.FileInfo
	content []byte
	hash    string
	parsed  *parser.ParseResult
}

// Build indexes vault into db honoring cfg.IgnoreGlobs. Safe to call
// against an already-populated db — unchanged files are skipped, vanished
// files are removed, and content-hash-matched renames preserve node ids
// (and therefore inbound edges).
func Build(vault string, db *store.DB, cfg config.Config) (*BuildResult, error) {
	start := time.Now()
	result := &BuildResult{}

	paths, err := walkVault(vault, cfg.IgnoreGlobs)
	if err != nil {
		return nil, fmt.Errorf("walk vault: %w", err)
	}

	idx := buildStemIndex(paths)

	dirty, skipped, err := collectDirty(vault, paths, db)
	if err != nil {
		return nil, err
	}
	result.Skipped = skipped

	// Diff walked paths against the sync table to find vanished paths,
	// then split those into true deletions vs renames by matching content
	// hashes against the dirty set.
	walkedSet := make(map[string]bool, len(paths))
	for _, p := range paths {
		walkedSet[p] = true
	}
	syncRows, err := db.AllSyncRows()
	if err != nil {
		return nil, err
	}
	dirtyByHash := make(map[string]int, len(dirty))
	for i, d := range dirty {
		dirtyByHash[d.hash] = i
	}
	var (
		deletedPaths []string
		renames      = map[string]string{} // oldPath → newPath
	)
	for _, row := range syncRows {
		if walkedSet[row.Path] {
			continue
		}
		if idxInDirty, ok := dirtyByHash[row.ContentHash]; ok {
			renames[row.Path] = dirty[idxInDirty].rel
			delete(dirtyByHash, row.ContentHash) // ensure 1:1 pairing
			continue
		}
		deletedPaths = append(deletedPaths, row.Path)
	}

	for i := range dirty {
		pr, err := parser.Parse(dirty[i].content, filepath.Join(vault, dirty[i].rel))
		if err != nil {
			return nil, fmt.Errorf("parse %q: %w", dirty[i].rel, err)
		}
		dirty[i].parsed = pr
	}

	err = db.WithTx(func(tx *sql.Tx) error {
		// Handle renames first: move the node to the new path so pass 1's
		// upsert finds the existing id rather than creating a new one. This
		// preserves every inbound edge pointing at the old path.
		for oldPath, newPath := range renames {
			if err := db.RenameNode(tx, oldPath, newPath); err != nil {
				return err
			}
			if err := db.DeleteSync(tx, oldPath); err != nil {
				return err
			}
			result.NotesRenamed++
		}

		// Handle true deletions: remove the node (cascade takes the edges)
		// and the sync row.
		for _, p := range deletedPaths {
			if err := db.DeleteNodeByPath(tx, p); err != nil {
				return err
			}
			if err := db.DeleteSync(tx, p); err != nil {
				return err
			}
			result.NotesRemoved++
		}

		pathToNodeID := make(map[string]int64, len(dirty))
		tagToID := make(map[string]int64)
		folderToID := make(map[string]int64)

		// Pass 1: upsert note nodes for every dirty file.
		for _, df := range dirty {
			sum := summary.Extract(df.parsed.Frontmatter, df.parsed.Body, df.parsed.Title, summary.DefaultMaxChars)
			id, err := db.UpsertNode(tx, graph.Node{
				Type:        graph.NodeNote,
				Path:        df.rel,
				Title:       df.parsed.Title,
				Summary:     sum,
				Body:        df.parsed.Body,
				WordCount:   df.parsed.WordCount,
				ModifiedAt:  df.info.ModTime(),
				ContentHash: df.hash,
				Frontmatter: df.parsed.Frontmatter,
			})
			if err != nil {
				return err
			}
			pathToNodeID[df.rel] = id
			result.NotesIndexed++
		}

		// Pass 2: reset and reinsert edges per source.
		for _, df := range dirty {
			sourceID := pathToNodeID[df.rel]

			if _, err := db.DeleteEdgesFromSource(tx, sourceID); err != nil {
				return err
			}

			for _, w := range df.parsed.Wikilinks {
				r := idx.resolveWikilink(w, df.rel)
				targetID, context, err := targetFor(tx, db, r, pathToNodeID, result)
				if err != nil {
					return err
				}
				if r.IsEmbed {
					if context != "" {
						context = context + "|embed"
					} else {
						context = "embed"
					}
				}
				if _, err := db.InsertEdge(tx, graph.Edge{
					SourceID:    sourceID,
					TargetID:    targetID,
					Type:        r.EdgeType(),
					Context:     context,
					SectionPath: w.InSection,
				}); err != nil {
					return err
				}
				result.EdgesInserted++
			}

			for _, tag := range df.parsed.Tags {
				tagPath := "tag:" + strings.ToLower(tag)
				tagID, ok := tagToID[tagPath]
				if !ok {
					id, err := db.UpsertNode(tx, graph.Node{
						Type:  graph.NodeTag,
						Path:  tagPath,
						Title: tag,
					})
					if err != nil {
						return err
					}
					tagToID[tagPath] = id
					tagID = id
					result.TagsCreated++
				}
				if _, err := db.InsertEdge(tx, graph.Edge{
					SourceID: sourceID,
					TargetID: tagID,
					Type:     graph.EdgeTaggedWith,
				}); err != nil {
					return err
				}
				result.EdgesInserted++
			}

			dir := filepath.ToSlash(filepath.Dir(df.rel))
			if dir != "." && dir != "" {
				folderPath := "folder:" + dir
				folderID, ok := folderToID[folderPath]
				if !ok {
					id, err := db.UpsertNode(tx, graph.Node{
						Type:  graph.NodeFolder,
						Path:  folderPath,
						Title: filepath.Base(dir),
					})
					if err != nil {
						return err
					}
					folderToID[folderPath] = id
					folderID = id
				}
				if _, err := db.InsertEdge(tx, graph.Edge{
					SourceID: sourceID,
					TargetID: folderID,
					Type:     graph.EdgeContainedIn,
				}); err != nil {
					return err
				}
				result.EdgesInserted++
			}

			if err := db.UpsertSync(tx, df.rel, df.info.ModTime().Unix(), df.info.Size(), df.hash); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	result.Duration = time.Since(start)
	return result, nil
}

// collectDirty walks the paths and returns the files whose
// (mtime, size, content_hash) have changed since the last sync.
//
// Fast path: when a file's (mtime, size) tuple matches the stored sync row,
// we trust it and skip os.ReadFile + hash entirely. For a no-op sync this
// turns O(n file reads + n hashes) into O(n stats).
//
// Using size alongside mtime defends against the same-second-edit race:
// on filesystems with second-resolution mtime (most), editing a file twice
// within the same second leaves mtime unchanged. An edit that preserves
// size AND keeps mtime constant would still slip by — that's a deliberate
// trade, documented so callers know the fast path is heuristic. The
// content-hash equality pass below also catches legitimate `touch`-style
// mtime bumps that didn't change bytes.
func collectDirty(vault string, paths []string, db *store.DB) ([]dirtyFile, int, error) {
	dirty := make([]dirtyFile, 0, len(paths))
	skipped := 0
	for _, rel := range paths {
		abs := filepath.Join(vault, rel)
		info, err := os.Stat(abs)
		if err != nil {
			return nil, 0, fmt.Errorf("stat %q: %w", rel, err)
		}

		prevMtime, prevSize, prevHash, err := db.GetSync(rel)
		if err != nil {
			return nil, 0, err
		}

		curMtime := info.ModTime().Unix()
		curSize := info.Size()

		// Fast path: (mtime, size) pair matches. Row was written with
		// v2 schema (prevSize > 0) so the comparison is meaningful.
		if prevMtime != 0 && prevSize > 0 && prevMtime == curMtime && prevSize == curSize {
			skipped++
			continue
		}

		content, err := os.ReadFile(abs)
		if err != nil {
			return nil, 0, fmt.Errorf("read %q: %w", rel, err)
		}
		hash := contentHash(content)

		// Slow path verified content-identical (e.g. `touch` or a v1 row
		// that didn't store size). Patch the sync row forward so the next
		// run hits the fast path, and skip re-indexing.
		if prevHash != "" && prevHash == hash {
			if err := db.WithTx(func(tx *sql.Tx) error {
				return db.UpsertSync(tx, rel, curMtime, curSize, prevHash)
			}); err != nil {
				return nil, 0, err
			}
			skipped++
			continue
		}

		dirty = append(dirty, dirtyFile{
			rel:     rel,
			info:    info,
			content: content,
			hash:    hash,
		})
	}
	return dirty, skipped, nil
}

// targetFor resolves an edge's target node id based on the ResolveResult.
// It looks up dirty-pass-1 ids first, then the DB for pre-existing nodes,
// and finally upserts a stub or shell as a last resort.
func targetFor(
	tx *sql.Tx,
	db *store.DB,
	r graph.ResolveResult,
	pathToNodeID map[string]int64,
	result *BuildResult,
) (int64, string, error) {
	switch r.Status {
	case graph.StatusMatched:
		if id, ok := pathToNodeID[r.ResolvedPath]; ok {
			return id, "", nil
		}
		n, err := db.GetNodeByPath(r.ResolvedPath)
		if err != nil {
			return 0, "", err
		}
		if n != nil {
			return n.ID, "", nil
		}
		// Defensive: stem index pointed somewhere unindexed. Insert shell.
		id, err := upsertShell(tx, db, r.ResolvedPath)
		return id, "", err

	case graph.StatusStub:
		stubPath := "_stub/" + r.RawTarget + ".md"
		id, err := db.UpsertNode(tx, graph.Node{
			Type:        graph.NodeNote,
			Path:        stubPath,
			Title:       r.RawTarget,
			Frontmatter: map[string]any{"_stub": true},
		})
		if err != nil {
			return 0, "", err
		}
		result.StubsCreated++
		return id, "stub", nil

	case graph.StatusAmbiguous:
		result.AmbiguousCount++
		// Pick the first candidate; mark the edge for later inspection.
		pick := r.Candidates[0]
		if id, ok := pathToNodeID[pick]; ok {
			return id, "ambiguous:first-candidate", nil
		}
		n, err := db.GetNodeByPath(pick)
		if err != nil {
			return 0, "", err
		}
		if n != nil {
			return n.ID, "ambiguous:first-candidate", nil
		}
		id, err := upsertShell(tx, db, pick)
		return id, "ambiguous:first-candidate", err

	default:
		return 0, "", fmt.Errorf("unknown resolve status %q", r.Status)
	}
}

// upsertShell inserts a minimal note at path if one doesn't exist,
// returning its id. Used as a defensive fallback in targetFor.
func upsertShell(tx *sql.Tx, db *store.DB, path string) (int64, error) {
	return db.UpsertNode(tx, graph.Node{
		Type:  graph.NodeNote,
		Path:  path,
		Title: strings.TrimSuffix(filepath.Base(path), ".md"),
	})
}

// contentHash returns the hex SHA-1 of content. SHA-1 is sufficient for
// change detection — collisions at vault scale are not a concern.
func contentHash(content []byte) string {
	sum := sha1.Sum(content)
	return hex.EncodeToString(sum[:])
}
