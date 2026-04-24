package builder

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/felixtorres/vault-graph/internal/config"
	"github.com/felixtorres/vault-graph/internal/store"
)

// Watcher keeps a vault-graph DB in sync with a vault directory by
// watching for filesystem changes and kicking off debounced rebuilds.
//
// Usage:
//
//	w, err := builder.NewWatcher(vault, db, cfg)
//	if err != nil { … }
//	go w.Run(ctx)
//
// Rebuilds are serialized — if events arrive during a rebuild, they
// are coalesced into the next debounce window.
type Watcher struct {
	Vault    string
	DB       *store.DB
	Cfg      config.Config
	Debounce time.Duration        // default 500ms
	Log      func(string, ...any) // optional; defaults to stderr
	Built    chan<- *BuildResult  // optional; tests use this to synchronize

	fsw *fsnotify.Watcher
	mu  sync.Mutex // guards watched
}

// DefaultDebounce is the wait time between the last event and a rebuild.
const DefaultDebounce = 500 * time.Millisecond

// NewWatcher constructs a Watcher and registers every non-ignored
// directory under vault with fsnotify. Call Run to start reacting to events.
func NewWatcher(vault string, db *store.DB, cfg config.Config) (*Watcher, error) {
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("fsnotify: %w", err)
	}
	w := &Watcher{
		Vault:    vault,
		DB:       db,
		Cfg:      cfg,
		Debounce: DefaultDebounce,
		fsw:      fsw,
	}
	if err := w.addTree(vault); err != nil {
		_ = fsw.Close()
		return nil, fmt.Errorf("register watchers: %w", err)
	}
	return w, nil
}

// addTree recursively adds every non-ignored subdirectory of root to the
// underlying fsnotify.Watcher.
func (w *Watcher) addTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel != "." && shouldIgnore(rel, w.Cfg.IgnoreGlobs) {
			return filepath.SkipDir
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		if err := w.fsw.Add(p); err != nil {
			return fmt.Errorf("watch %q: %w", p, err)
		}
		return nil
	})
}

// Run blocks until ctx is cancelled. Events on ignored paths are dropped;
// every other event resets the debounce timer. When the timer fires, a
// single Build runs. If the build errors, it's logged and the loop
// continues — one bad rebuild doesn't take down the serve process.
func (w *Watcher) Run(ctx context.Context) error {
	defer w.fsw.Close()

	log := w.Log
	if log == nil {
		log = func(string, ...any) {}
	}

	if w.Debounce <= 0 {
		w.Debounce = DefaultDebounce
	}

	var (
		timer   *time.Timer
		timerC  <-chan time.Time
		pending bool
	)
	reset := func() {
		if timer == nil {
			timer = time.NewTimer(w.Debounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(w.Debounce)
		}
		timerC = timer.C
		pending = true
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case event, ok := <-w.fsw.Events:
			if !ok {
				return nil
			}
			if w.shouldReactTo(event) {
				// A new directory gets its own watch so we see its children.
				if event.Op&fsnotify.Create != 0 {
					if info, err := statDir(event.Name); err == nil && info.IsDir() {
						_ = w.addTree(event.Name)
					}
				}
				reset()
			}

		case err, ok := <-w.fsw.Errors:
			if !ok {
				return nil
			}
			log("watch error: %v", err)

		case <-timerC:
			timerC = nil
			if !pending {
				continue
			}
			pending = false
			res, err := Build(w.Vault, w.DB, w.Cfg)
			if err != nil {
				log("rebuild failed: %v", err)
				continue
			}
			if res.NotesIndexed+res.NotesRemoved+res.NotesRenamed == 0 {
				continue
			}
			log("rebuilt: indexed=%d removed=%d renamed=%d edges=%d",
				res.NotesIndexed, res.NotesRemoved, res.NotesRenamed, res.EdgesInserted)
			if w.Built != nil {
				select {
				case w.Built <- res:
				default:
				}
			}
		}
	}
}

// Close releases the underlying fsnotify.Watcher. Run closes it too on
// normal exit; Close is a safety net for error paths before Run starts.
func (w *Watcher) Close() error {
	if w.fsw == nil {
		return nil
	}
	return w.fsw.Close()
}

// shouldReactTo filters out events that aren't interesting:
//   - CHMOD-only events (no content change)
//   - events inside ignored directories
//   - non-.md files (but we keep dir CREATEs so addTree can pick them up)
func (w *Watcher) shouldReactTo(e fsnotify.Event) bool {
	if e.Op == fsnotify.Chmod {
		return false
	}
	rel, err := filepath.Rel(w.Vault, e.Name)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	if shouldIgnore(rel, w.Cfg.IgnoreGlobs) {
		return false
	}
	// Directory CREATE: need to add it to the watcher, and treat it as
	// worth a rebuild so any files created inside get picked up on the
	// next walk.
	if e.Op&fsnotify.Create != 0 {
		if info, err := statDir(e.Name); err == nil && info.IsDir() {
			return true
		}
	}
	// Regular file event: only react to markdown.
	return strings.HasSuffix(strings.ToLower(rel), ".md")
}

// statDir wraps os.Stat. fsnotify's event carries only a name, so we need
// to stat after the fact — the file might be gone by the time we look
// (delete events), in which case we return the error and skip.
func statDir(name string) (fs.FileInfo, error) {
	return os.Stat(name)
}
