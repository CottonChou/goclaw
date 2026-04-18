package mdstore

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watcher recursively watches a MdStore's roots and re-indexes any markdown
// file that changes. It debounces multiple events on the same file (typical
// editors save in several writes within milliseconds).
type Watcher struct {
	store    *MdStore
	debounce time.Duration

	mu      sync.Mutex
	pending map[string]*time.Timer

	w   *fsnotify.Watcher
	log *log.Logger
}

// NewWatcher constructs a Watcher. Pass nil logger to disable output.
func NewWatcher(store *MdStore, debounce time.Duration, logger *log.Logger) (*Watcher, error) {
	if debounce <= 0 {
		debounce = 500 * time.Millisecond
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = log.New(os.Stderr, "[mdwatcher] ", log.LstdFlags)
	}
	return &Watcher{
		store:    store,
		debounce: debounce,
		pending:  make(map[string]*time.Timer),
		w:        w,
		log:      logger,
	}, nil
}

// Start spawns the watch goroutine; it returns once all roots have been
// added. The goroutine exits when ctx is cancelled.
func (w *Watcher) Start(ctx context.Context) error {
	for _, root := range w.store.cfg.Roots {
		if err := w.addTree(root); err != nil {
			return err
		}
	}
	go w.run(ctx)
	return nil
}

// Close stops watching and releases the underlying fsnotify watcher.
func (w *Watcher) Close() error {
	w.mu.Lock()
	for path, t := range w.pending {
		t.Stop()
		delete(w.pending, path)
	}
	w.mu.Unlock()
	return w.w.Close()
}

func (w *Watcher) addTree(root string) error {
	root = filepath.Clean(root)
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			return nil
		}
		base := info.Name()
		if base == ".memory" || base == ".git" || base == "node_modules" {
			return filepath.SkipDir
		}
		if err := w.w.Add(path); err != nil {
			w.log.Printf("watch %s: %v", path, err)
		}
		return nil
	})
}

func (w *Watcher) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			w.handle(ev)
		case err, ok := <-w.w.Errors:
			if !ok {
				return
			}
			w.log.Printf("error: %v", err)
		}
	}
}

func (w *Watcher) handle(ev fsnotify.Event) {
	// New directory created: start watching it too.
	if ev.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
			_ = w.addTree(ev.Name)
			return
		}
	}
	if !strings.HasSuffix(strings.ToLower(ev.Name), ".md") {
		return
	}
	w.schedule(ev.Name, ev.Op&fsnotify.Remove != 0 || ev.Op&fsnotify.Rename != 0)
}

func (w *Watcher) schedule(path string, removed bool) {
	w.mu.Lock()
	if t, ok := w.pending[path]; ok {
		t.Stop()
	}
	w.pending[path] = time.AfterFunc(w.debounce, func() {
		w.mu.Lock()
		delete(w.pending, path)
		w.mu.Unlock()
		w.process(path, removed)
	})
	w.mu.Unlock()
}

func (w *Watcher) process(path string, removed bool) {
	if removed {
		if err := w.store.RemoveFile(path); err != nil {
			w.log.Printf("remove %s: %v", path, err)
		}
		return
	}
	if _, err := os.Stat(path); err != nil {
		// File vanished between event and processing; treat as remove.
		_ = w.store.RemoveFile(path)
		return
	}
	if err := w.store.IndexFile(path); err != nil {
		w.log.Printf("index %s: %v", path, err)
		return
	}
	if err := w.store.Persist(); err != nil {
		w.log.Printf("persist: %v", err)
	}
}
