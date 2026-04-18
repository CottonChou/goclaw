// Package mdfirst wires up the markdown-first memory backend.
//
// The `memory` package owns the data types and interfaces; mdstore implements
// memory.Store on top of *.md files; this package glues the two together
// behind a memory.MemorySearchManager so the rest of goclaw (CLI, agent
// tools) only has to talk to one stable interface.
package mdfirst

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/smallnest/goclaw/config"
	"github.com/smallnest/goclaw/memory"
	"github.com/smallnest/goclaw/memory/mdstore"
)

// SearchManager is the markdown-first memory.MemorySearchManager.
type SearchManager struct {
	store     *mdstore.MdStore
	manager   *memory.MemoryManager
	provider  memory.EmbeddingProvider
	cfg       config.MdFirstConfig
	workspace string
}

// New constructs a SearchManager from a high-level memory config.
//
//   - cfg.MdFirst.Roots — defaults to [workspace] if empty.
//   - cfg.MdFirst.IndexDir — defaults to <workspace>/.memory/index.
//   - cfg.MdFirst.Embedding — must yield a usable provider; falls back to
//     OPENAI_API_KEY when no explicit key is configured.
func New(cfg config.MemoryConfig, workspace string) (*SearchManager, error) {
	mdc := cfg.MdFirst
	if len(mdc.Roots) == 0 {
		mdc.Roots = []string{workspace}
	}
	if mdc.IndexDir == "" {
		mdc.IndexDir = filepath.Join(workspace, ".memory", "index")
	}

	provider, err := buildProvider(mdc.Embedding)
	if err != nil {
		return nil, fmt.Errorf("mdfirst: build embedding provider: %w", err)
	}

	store, err := mdstore.New(mdstore.Config{
		Provider:     provider,
		Roots:        mdc.Roots,
		IncludeGlobs: mdc.Includes,
		ExcludeGlobs: mdc.Excludes,
		IndexDir:     mdc.IndexDir,
	})
	if err != nil {
		return nil, fmt.Errorf("mdfirst: open store: %w", err)
	}

	mgr, err := memory.NewMemoryManager(memory.ManagerConfig{
		Store:        store,
		Provider:     provider,
		CacheMaxSize: 1000,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}

	return &SearchManager{
		store:     store,
		manager:   mgr,
		provider:  provider,
		cfg:       mdc,
		workspace: workspace,
	}, nil
}

// Search returns relevant memories for the given natural-language query.
//
// When opts.Hybrid is true we bypass MemoryManager so the FTS index can
// see the raw query text (memory.Store.Search only takes a vector). MMR,
// temporal decay and citations are applied uniformly afterwards.
func (m *SearchManager) Search(ctx context.Context, query string, opts memory.SearchOptions) ([]*memory.SearchResult, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	if !opts.Hybrid {
		return m.manager.Search(ctx, query, opts)
	}
	queryVec, err := m.provider.Embed(query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	results, err := m.store.SearchHybrid(query, queryVec, opts)
	if err != nil {
		return nil, err
	}
	if opts.TemporalDecay != nil && opts.TemporalDecay.Enabled {
		results = memory.ApplyTemporalDecay(results, *opts.TemporalDecay)
	}
	if opts.MMR != nil && opts.MMR.Enabled {
		results = memory.ApplyMMR(results, *opts.MMR)
	}
	if opts.IncludeCitations {
		for _, r := range results {
			r.Citation = memory.FormatCitation(&r.VectorEmbedding)
		}
	}
	return results, nil
}

// Add stores a one-off memory through the underlying store. Higher-level
// callers (e.g. MemoryAddTool) should usually write the content to a
// markdown file and then invoke IndexFile() instead.
func (m *SearchManager) Add(ctx context.Context, text string, source memory.MemorySource, memType memory.MemoryType, metadata memory.MemoryMetadata) error {
	_, err := m.manager.AddMemory(ctx, text, source, memType, metadata)
	return err
}

// IndexFile (re)indexes a single markdown file and persists the catalog.
func (m *SearchManager) IndexFile(path string) error {
	if err := m.store.IndexFile(path); err != nil {
		return err
	}
	return m.store.Persist()
}

// ReindexAll walks every root and refreshes the entire catalog.
func (m *SearchManager) ReindexAll() error { return m.store.ReindexAll() }

// Store exposes the underlying MdStore for advanced operations like
// attaching an fsnotify Watcher.
func (m *SearchManager) Store() *mdstore.MdStore { return m.store }

// GetStatus returns diagnostic data for `goclaw memory status`.
func (m *SearchManager) GetStatus() map[string]interface{} {
	stats := m.store.Stats()
	out := map[string]interface{}{
		"backend":       "mdfirst",
		"index_dir":     stats.IndexDir,
		"file_count":    stats.Files,
		"chunk_count":   stats.Chunks,
		"vectors":       stats.VectorsLoaded,
		"dimension":     stats.Dimension,
		"roots":         m.cfg.Roots,
		"watch_enabled": m.cfg.Watch.Enabled,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s, err := m.manager.GetStats(ctx); err == nil {
		out["total_count"] = s.TotalCount
		out["cache_size"] = s.CacheSize
	}
	return out
}

// Close releases the underlying manager and store resources.
func (m *SearchManager) Close() error { return m.manager.Close() }

// GetSearchManager is the public factory consumed by CLI/agent code.
//
// Returns a memory.MemorySearchManager so callers don't depend on the
// concrete type. The legacy "builtin" / "qmd" backend names are silently
// upgraded to "mdfirst" for backward compatibility.
func GetSearchManager(cfg config.MemoryConfig, workspace string) (memory.MemorySearchManager, error) {
	switch cfg.Backend {
	case "", "mdfirst", "builtin", "qmd":
		cfg.Backend = "mdfirst"
		return New(cfg, workspace)
	default:
		return nil, fmt.Errorf("unknown memory backend %q (only 'mdfirst' is supported)", cfg.Backend)
	}
}

// buildProvider constructs an EmbeddingProvider from MdEmbeddingConfig.
//
// OpenAI is the default; APIKey precedence is config → OPENAI_API_KEY env.
// Gemini is also wired through for parity with the existing embeddings.go.
func buildProvider(cfg config.MdEmbeddingConfig) (memory.EmbeddingProvider, error) {
	provider := cfg.Provider
	if provider == "" {
		provider = "openai"
	}
	switch provider {
	case "openai":
		key := cfg.APIKey
		if key == "" {
			key = os.Getenv("OPENAI_API_KEY")
		}
		if key == "" {
			return nil, fmt.Errorf("openai: API key required (memory.mdfirst.embedding.api_key or OPENAI_API_KEY)")
		}
		oc := memory.DefaultOpenAIConfig(key)
		if cfg.Model != "" {
			oc.Model = cfg.Model
		}
		if cfg.BaseURL != "" {
			oc.BaseURL = cfg.BaseURL
		}
		return memory.NewOpenAIProvider(oc)
	case "gemini":
		key := cfg.APIKey
		if key == "" {
			key = os.Getenv("GEMINI_API_KEY")
		}
		if key == "" {
			return nil, fmt.Errorf("gemini: API key required")
		}
		return memory.NewGeminiProvider(key, cfg.Model)
	default:
		return nil, fmt.Errorf("unsupported embedding provider %q", provider)
	}
}
