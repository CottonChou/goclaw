package mdstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/smallnest/goclaw/memory"
)

// MdStore is a markdown-first implementation of memory.Store.
//
// It treats *.md files in the workspace as the single source of truth.
// Vectors and a tiny inverted index are kept under indexDir as a sidecar
// (catalog.json + embeddings.bin), but the markdown is what ships with
// the user's data — delete the index dir and a fresh `goclaw memory index`
// reproduces the same searchable state.
type MdStore struct {
	mu sync.RWMutex

	cfg      Config
	provider memory.EmbeddingProvider

	catalog *catalogFile
	emb     *embeddingsFile
	fts     *ftsIndex

	// vectorCache is the in-memory copy of every vector (id -> vec).
	// We keep them all in RAM for fast cosine search; for very large
	// corpora this would grow to ~ N * dim * 4 bytes. With OpenAI's
	// 1536-dim small model that's ~6KB per chunk — 100k chunks ≈ 600MB.
	vectorCache map[string][]float32

	// extraEntries holds entries that came in via Add() but were not
	// derived from a markdown file (e.g. session memories).
	// They live in the catalog under the synthetic file path "_session".
	chunker *Chunker
}

// Config controls MdStore behavior.
type Config struct {
	// Provider supplies embeddings.
	Provider memory.EmbeddingProvider

	// Roots is the list of directories to scan for *.md files. The first
	// non-empty element is also used as the default destination for chunks
	// added via Add() that don't come with a FilePath.
	Roots []string

	// IncludeGlobs / ExcludeGlobs filter the files within Roots. When
	// IncludeGlobs is empty, "**/*.md" is assumed.
	IncludeGlobs []string
	ExcludeGlobs []string

	// IndexDir is where catalog.json + embeddings.bin live.
	// Defaults to <Roots[0]>/.memory/index/.
	IndexDir string

	// Chunker tweaks chunk granularity. Defaults are usually fine.
	Chunker ChunkerConfig
}

// New constructs a store but does NOT scan disk; call ReindexAll() for that.
func New(cfg Config) (*MdStore, error) {
	if cfg.Provider == nil {
		return nil, fmt.Errorf("mdstore: embedding provider is required")
	}
	if len(cfg.Roots) == 0 {
		return nil, fmt.Errorf("mdstore: at least one root directory is required")
	}
	if cfg.IndexDir == "" {
		cfg.IndexDir = filepath.Join(cfg.Roots[0], ".memory", "index")
	}
	if len(cfg.IncludeGlobs) == 0 {
		cfg.IncludeGlobs = []string{"**/*.md"}
	}
	if cfg.Chunker == (ChunkerConfig{}) {
		cfg.Chunker = DefaultChunkerConfig()
	}

	if err := os.MkdirAll(cfg.IndexDir, 0o755); err != nil {
		return nil, fmt.Errorf("mdstore: create index dir: %w", err)
	}

	cat, err := loadCatalog(cfg.IndexDir)
	if err != nil {
		return nil, err
	}
	dim := cfg.Provider.Dimension()
	if cat.Dimension == 0 {
		cat.Dimension = dim
	} else if cat.Dimension != dim {
		return nil, fmt.Errorf("mdstore: catalog dimension %d != provider dimension %d (delete %s to reindex)",
			cat.Dimension, dim, cfg.IndexDir)
	}

	emb, err := openEmbeddings(filepath.Join(cfg.IndexDir, "embeddings.bin"), dim)
	if err != nil {
		return nil, err
	}

	s := &MdStore{
		cfg:         cfg,
		provider:    cfg.Provider,
		catalog:     cat,
		emb:         emb,
		fts:         newFTSIndex(),
		vectorCache: make(map[string][]float32, len(cat.Entries)),
		chunker:     NewChunker(cfg.Chunker),
	}

	// Hydrate vector cache + FTS index from disk.
	vecs, err := emb.ReadAll(cat.Entries)
	if err != nil {
		return nil, fmt.Errorf("mdstore: load embeddings: %w", err)
	}
	for id, v := range vecs {
		s.vectorCache[id] = v
	}
	for id, e := range cat.Entries {
		s.fts.Add(id, e.Text)
		_ = id
	}

	return s, nil
}

// ----- Public maintenance API -----

// ReindexAll walks every root and (re)indexes every markdown file that
// changed (mtime / size differs from what's in catalog), then writes the
// catalog back to disk.
func (s *MdStore) ReindexAll() error {
	files, err := s.discoverFiles()
	if err != nil {
		return err
	}
	for _, abs := range files {
		if err := s.IndexFile(abs); err != nil {
			return fmt.Errorf("index %s: %w", abs, err)
		}
	}
	// Drop entries for files that no longer exist.
	for relOrAbs := range s.catalog.Files {
		if _, err := os.Stat(s.catalog.Files[relOrAbs].AbsPath); os.IsNotExist(err) {
			s.removeFileLocked(relOrAbs)
		}
	}
	return s.persist()
}

// IndexFile re-indexes a single markdown file. If the file's hash matches
// what's already in the catalog, this is a no-op.
func (s *MdStore) IndexFile(abs string) error {
	abs = filepath.Clean(abs)
	src, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	hash := sha256Hex(src)
	relKey := s.relKey(abs)

	s.mu.Lock()
	if existing, ok := s.catalog.Files[relKey]; ok && existing.Hash == hash {
		s.mu.Unlock()
		return nil // unchanged
	}
	// Drop old chunks for this file.
	if existing, ok := s.catalog.Files[relKey]; ok {
		for _, id := range existing.ChunkIDs {
			delete(s.catalog.Entries, id)
			delete(s.vectorCache, id)
			s.fts.Remove(id)
		}
	}
	s.mu.Unlock()

	chunks := s.chunker.ChunkBytes(src, abs, relKey)
	if len(chunks) == 0 {
		s.mu.Lock()
		s.catalog.Files[relKey] = fileMetadata{
			AbsPath: abs,
			ModTime: st.ModTime(),
			Size:    st.Size(),
			Hash:    hash,
		}
		s.mu.Unlock()
		return nil
	}

	// Compute embeddings (in batches).
	source := s.detectSource(abs)
	memType := memory.MemoryTypeFact
	now := time.Now()

	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Content
	}
	vectors, err := s.embedBatch(texts)
	if err != nil {
		return fmt.Errorf("embed: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	chunkIDs := make([]string, 0, len(chunks))
	for i, c := range chunks {
		id := chunkID(relKey, c.ChunkIdx)
		off, err := s.emb.Append(vectors[i])
		if err != nil {
			return fmt.Errorf("append vector: %w", err)
		}
		entry := &catalogEntry{
			ID:            id,
			Text:          c.Content,
			Source:        string(source),
			Type:          string(memType),
			FilePath:      abs,
			RelPath:       relKey,
			HeadingPath:   c.HeadingPath,
			Heading:       c.Heading,
			StartLine:     c.StartLine,
			EndLine:       c.EndLine,
			ChunkIdx:      c.ChunkIdx,
			Hash:          c.Hash,
			CreatedAt:     now,
			UpdatedAt:     now,
			VectorOffset:  off,
			VectorPresent: true,
		}
		s.catalog.Entries[id] = entry
		s.vectorCache[id] = vectors[i]
		s.fts.Add(id, c.Content)
		chunkIDs = append(chunkIDs, id)
	}

	s.catalog.Files[relKey] = fileMetadata{
		AbsPath:  abs,
		ModTime:  st.ModTime(),
		Size:     st.Size(),
		Hash:     hash,
		ChunkIDs: chunkIDs,
	}
	return nil
}

// RemoveFile drops every chunk derived from abs.
func (s *MdStore) RemoveFile(abs string) error {
	abs = filepath.Clean(abs)
	relKey := s.relKey(abs)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeFileLocked(relKey)
	return s.persistLocked()
}

// Persist writes the catalog to disk. Embeddings are flushed on each Append
// so this only writes JSON metadata.
func (s *MdStore) Persist() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistLocked()
}

func (s *MdStore) persist() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistLocked()
}

func (s *MdStore) persistLocked() error {
	return saveCatalog(s.cfg.IndexDir, s.catalog)
}

// ----- memory.Store implementation -----

// Add stores a one-off memory (e.g., a session note). The text is appended
// to a synthetic file under IndexDir/_session.md and indexed normally.
//
// Note: for memories destined for MEMORY.md / daily notes, the higher-level
// MemoryAddTool writes the markdown directly and triggers IndexFile().
// Add() exists mainly for the memory.MemoryManager.AddMemory() path used
// by tests and by ad-hoc programmatic use.
func (s *MdStore) Add(ve *memory.VectorEmbedding) error {
	if ve == nil || ve.Text == "" {
		return fmt.Errorf("mdstore: empty embedding")
	}
	if ve.ID == "" {
		ve.ID = fmt.Sprintf("session/%s#%d", time.Now().UTC().Format("20060102"), time.Now().UnixNano())
	}
	if ve.CreatedAt.IsZero() {
		ve.CreatedAt = time.Now()
	}
	ve.UpdatedAt = time.Now()

	if len(ve.Vector) == 0 {
		v, err := s.provider.Embed(ve.Text)
		if err != nil {
			return fmt.Errorf("mdstore: embed: %w", err)
		}
		ve.Vector = v
		ve.Dimension = len(v)
	}
	if len(ve.Vector) != s.cfg.Provider.Dimension() {
		return fmt.Errorf("mdstore: vector dim %d != provider dim %d",
			len(ve.Vector), s.cfg.Provider.Dimension())
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	off, err := s.emb.Append(ve.Vector)
	if err != nil {
		return err
	}
	source := ve.Source
	if source == "" {
		source = memory.MemorySourceSession
	}
	memType := ve.Type
	if memType == "" {
		memType = memory.MemoryTypeFact
	}
	entry := &catalogEntry{
		ID:            ve.ID,
		Text:          ve.Text,
		Source:        string(source),
		Type:          string(memType),
		FilePath:      ve.Metadata.FilePath,
		StartLine:     ve.Metadata.LineNumber,
		EndLine:       ve.Metadata.EndLineNumber,
		Hash:          sha256Hex([]byte(ve.Text)),
		CreatedAt:     ve.CreatedAt,
		UpdatedAt:     ve.UpdatedAt,
		Tags:          append([]string(nil), ve.Metadata.Tags...),
		Importance:    ve.Metadata.Importance,
		AccessCount:   ve.Metadata.AccessCount,
		LastAccessed:  ve.Metadata.LastAccessed,
		VectorOffset:  off,
		VectorPresent: true,
	}
	s.catalog.Entries[ve.ID] = entry
	s.vectorCache[ve.ID] = append([]float32(nil), ve.Vector...)
	s.fts.Add(ve.ID, ve.Text)
	return s.persistLocked()
}

// AddBatch is a simple loop over Add (the embedding provider supports
// batching; we batch for chunked file indexing in IndexFile, not here).
func (s *MdStore) AddBatch(ves []*memory.VectorEmbedding) error {
	for _, ve := range ves {
		if err := s.Add(ve); err != nil {
			return err
		}
	}
	return nil
}

// Search performs vector similarity (and optionally hybrid FTS) search.
//
// The MemoryManager normally wraps this and applies MMR / temporal decay
// on top of what we return.
func (s *MdStore) Search(query []float32, opts memory.SearchOptions) ([]*memory.SearchResult, error) {
	if len(query) == 0 {
		return nil, fmt.Errorf("mdstore: empty query vector")
	}
	if opts.Limit <= 0 {
		opts.Limit = 10
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	sourceFilter := makeSourceFilter(opts.Sources)
	typeFilter := makeTypeFilter(opts.Types)

	type scored struct {
		id    string
		entry *catalogEntry
		vScore float64
	}
	candidates := make([]scored, 0, len(s.vectorCache))
	for id, vec := range s.vectorCache {
		entry := s.catalog.Entries[id]
		if entry == nil {
			continue
		}
		if sourceFilter != nil && !sourceFilter[memory.MemorySource(entry.Source)] {
			continue
		}
		if typeFilter != nil && !typeFilter[memory.MemoryType(entry.Type)] {
			continue
		}
		sim := cosine(query, vec)
		candidates = append(candidates, scored{id: id, entry: entry, vScore: sim})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].vScore > candidates[j].vScore })

	// Take top K * 3 vector hits (oversample for hybrid merging),
	// then optionally combine with FTS.
	overK := opts.Limit * 3
	if overK < 30 {
		overK = 30
	}
	if overK > len(candidates) {
		overK = len(candidates)
	}
	candidates = candidates[:overK]

	// Build initial results with vector score normalized to [0,1].
	results := make([]*memory.SearchResult, 0, len(candidates))
	for _, c := range candidates {
		// OpenAI / Gemini embeddings are L2-normalized, so cosine is
		// effectively dot product in roughly [0, 1] for related text.
		// Clamp to [0,1] just in case.
		score := c.vScore
		if score < 0 {
			score = 0
		}
		if score > 1 {
			score = 1
		}
		r := s.toSearchResult(c.entry, score)
		r.VectorScore = score
		results = append(results, r)
	}

	// Note: FTS keyword fusion needs the raw query text, which the
	// memory.Store.Search signature does not provide. Callers that want
	// hybrid scoring should use SearchHybrid() instead.
	_ = opts.Hybrid

	// Apply MinScore.
	if opts.MinScore > 0 {
		filtered := results[:0]
		for _, r := range results {
			if r.Score >= opts.MinScore {
				filtered = append(filtered, r)
			}
		}
		results = filtered
	}
	// Trim to limit.
	if len(results) > opts.Limit {
		results = results[:opts.Limit]
	}
	return results, nil
}

// SearchHybrid combines vector search with the in-memory FTS over the same
// raw query string. It is exposed so wrappers (e.g. mdSearchManager) that
// know the original query string can call it directly. The standard
// memory.Store.Search method only sees the embedding vector.
func (s *MdStore) SearchHybrid(query string, queryVec []float32, opts memory.SearchOptions) ([]*memory.SearchResult, error) {
	if opts.Limit <= 0 {
		opts.Limit = 10
	}
	vecResults, err := s.Search(queryVec, opts)
	if err != nil {
		return nil, err
	}
	if !opts.Hybrid || query == "" {
		return vecResults, nil
	}

	s.mu.RLock()
	ftsHits := s.fts.Search(query, opts.Limit*3)
	// Normalize FTS scores to [0,1] using the top score as denominator.
	var maxFTS float64
	for _, h := range ftsHits {
		if h.Score > maxFTS {
			maxFTS = h.Score
		}
	}

	resultsByID := make(map[string]*memory.SearchResult, len(vecResults))
	for _, r := range vecResults {
		resultsByID[r.ID] = r
	}

	vw := opts.VectorWeight
	if vw == 0 {
		vw = 0.7
	}
	tw := opts.TextWeight
	if tw == 0 {
		tw = 0.3
	}

	for _, h := range ftsHits {
		ts := 0.0
		if maxFTS > 0 {
			ts = h.Score / maxFTS
		}
		if r, ok := resultsByID[h.DocID]; ok {
			r.TextScore = ts
			r.Score = r.VectorScore*vw + ts*tw
		} else {
			entry := s.catalog.Entries[h.DocID]
			if entry == nil {
				continue
			}
			r := s.toSearchResult(entry, ts*tw)
			r.TextScore = ts
			vecResults = append(vecResults, r)
			resultsByID[h.DocID] = r
		}
	}
	s.mu.RUnlock()

	// Re-apply weights to vector-only matches that didn't get an FTS hit.
	for _, r := range vecResults {
		if r.TextScore == 0 {
			r.Score = r.VectorScore * vw
		}
	}

	sort.Slice(vecResults, func(i, j int) bool { return vecResults[i].Score > vecResults[j].Score })
	if opts.MinScore > 0 {
		filtered := vecResults[:0]
		for _, r := range vecResults {
			if r.Score >= opts.MinScore {
				filtered = append(filtered, r)
			}
		}
		vecResults = filtered
	}
	if len(vecResults) > opts.Limit {
		vecResults = vecResults[:opts.Limit]
	}
	return vecResults, nil
}

// Get retrieves a memory by ID.
func (s *MdStore) Get(id string) (*memory.VectorEmbedding, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.catalog.Entries[id]
	if !ok {
		return nil, fmt.Errorf("mdstore: not found: %s", id)
	}
	ve := s.entryToEmbedding(entry)
	return ve, nil
}

// Delete removes a memory by ID. The embedding bytes remain in
// embeddings.bin (it's append-only); they're considered orphaned and a
// future Compact() can rewrite the file. Catalog & FTS are updated.
func (s *MdStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.catalog.Entries[id]; !ok {
		return nil
	}
	delete(s.catalog.Entries, id)
	delete(s.vectorCache, id)
	s.fts.Remove(id)
	return s.persistLocked()
}

// Update replaces an existing entry's text/embedding/metadata.
func (s *MdStore) Update(ve *memory.VectorEmbedding) error {
	if ve == nil || ve.ID == "" {
		return fmt.Errorf("mdstore: id required")
	}
	if len(ve.Vector) == 0 {
		v, err := s.provider.Embed(ve.Text)
		if err != nil {
			return err
		}
		ve.Vector = v
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.catalog.Entries[ve.ID]
	if !ok {
		return fmt.Errorf("mdstore: not found: %s", ve.ID)
	}
	off, err := s.emb.Append(ve.Vector)
	if err != nil {
		return err
	}
	entry.Text = ve.Text
	entry.UpdatedAt = time.Now()
	entry.VectorOffset = off
	entry.VectorPresent = true
	if ve.Metadata.FilePath != "" {
		entry.FilePath = ve.Metadata.FilePath
	}
	s.vectorCache[ve.ID] = append([]float32(nil), ve.Vector...)
	s.fts.Add(ve.ID, ve.Text)
	return s.persistLocked()
}

// List returns all memories matching filter.
func (s *MdStore) List(filter func(*memory.VectorEmbedding) bool) ([]*memory.VectorEmbedding, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*memory.VectorEmbedding, 0, len(s.catalog.Entries))
	for _, e := range s.catalog.Entries {
		ve := s.entryToEmbedding(e)
		if filter == nil || filter(ve) {
			out = append(out, ve)
		}
	}
	return out, nil
}

// Close flushes the catalog. embeddings.bin is always durable.
func (s *MdStore) Close() error {
	return s.Persist()
}

// Stats returns counts for diagnostics.
func (s *MdStore) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Stats{
		Files:         len(s.catalog.Files),
		Chunks:        len(s.catalog.Entries),
		VectorsLoaded: len(s.vectorCache),
		Dimension:     s.catalog.Dimension,
		IndexDir:      s.cfg.IndexDir,
	}
}

// Stats is what `goclaw memory status` prints.
type Stats struct {
	Files         int
	Chunks        int
	VectorsLoaded int
	Dimension     int
	IndexDir      string
}

// ----- helpers -----

func (s *MdStore) discoverFiles() ([]string, error) {
	seen := make(map[string]struct{})
	var out []string
	for _, root := range s.cfg.Roots {
		root = filepath.Clean(root)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil // skip unreadable
			}
			if info.IsDir() {
				name := info.Name()
				if name == ".memory" || name == ".git" || name == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(path), ".md") {
				return nil
			}
			if s.isExcluded(path) {
				return nil
			}
			if _, ok := seen[path]; ok {
				return nil
			}
			seen[path] = struct{}{}
			out = append(out, path)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *MdStore) isExcluded(path string) bool {
	for _, p := range s.cfg.ExcludeGlobs {
		matched, _ := filepath.Match(p, filepath.Base(path))
		if matched {
			return true
		}
	}
	return false
}

func (s *MdStore) relKey(abs string) string {
	for _, root := range s.cfg.Roots {
		root = filepath.Clean(root) + string(os.PathSeparator)
		if strings.HasPrefix(abs, root) {
			return abs[len(root):]
		}
	}
	return abs
}

func (s *MdStore) detectSource(abs string) memory.MemorySource {
	base := filepath.Base(abs)
	switch base {
	case "MEMORY.md":
		return memory.MemorySourceLongTerm
	}
	// YYYY-MM-DD.md → daily
	if len(base) == 13 && base[4] == '-' && base[7] == '-' && strings.HasSuffix(base, ".md") {
		return memory.MemorySourceDaily
	}
	return memory.MemorySourceLongTerm
}

func (s *MdStore) embedBatch(texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	max := s.provider.MaxBatchSize()
	if max <= 0 {
		max = len(texts)
	}
	out := make([][]float32, 0, len(texts))
	for i := 0; i < len(texts); i += max {
		end := i + max
		if end > len(texts) {
			end = len(texts)
		}
		vecs, err := s.provider.EmbedBatch(texts[i:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

func (s *MdStore) removeFileLocked(relKey string) {
	fm, ok := s.catalog.Files[relKey]
	if !ok {
		return
	}
	for _, id := range fm.ChunkIDs {
		delete(s.catalog.Entries, id)
		delete(s.vectorCache, id)
		s.fts.Remove(id)
	}
	delete(s.catalog.Files, relKey)
}

func (s *MdStore) toSearchResult(entry *catalogEntry, score float64) *memory.SearchResult {
	ve := s.entryToEmbedding(entry)
	r := &memory.SearchResult{
		VectorEmbedding: *ve,
		Score:           score,
		MatchedText:     entry.Text,
	}
	if entry.HeadingPath != "" {
		r.Highlight = entry.HeadingPath
	}
	return r
}

func (s *MdStore) entryToEmbedding(entry *catalogEntry) *memory.VectorEmbedding {
	ve := &memory.VectorEmbedding{
		ID:        entry.ID,
		Text:      entry.Text,
		Source:    memory.MemorySource(entry.Source),
		Type:      memory.MemoryType(entry.Type),
		Dimension: s.catalog.Dimension,
		CreatedAt: entry.CreatedAt,
		UpdatedAt: entry.UpdatedAt,
		Metadata: memory.MemoryMetadata{
			FilePath:      entry.FilePath,
			LineNumber:    entry.StartLine,
			EndLineNumber: entry.EndLine,
			Tags:          append([]string(nil), entry.Tags...),
			Importance:    entry.Importance,
			AccessCount:   entry.AccessCount,
			LastAccessed:  entry.LastAccessed,
		},
	}
	if v, ok := s.vectorCache[entry.ID]; ok {
		ve.Vector = v
	}
	return ve
}

func chunkID(relKey string, idx int) string {
	if relKey == "" {
		return fmt.Sprintf("session#chunk-%d", idx)
	}
	return fmt.Sprintf("%s#chunk-%d", relKey, idx)
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func makeSourceFilter(sources []memory.MemorySource) map[memory.MemorySource]bool {
	if len(sources) == 0 {
		return nil
	}
	m := make(map[memory.MemorySource]bool, len(sources))
	for _, s := range sources {
		m[s] = true
	}
	return m
}

func makeTypeFilter(types []memory.MemoryType) map[memory.MemoryType]bool {
	if len(types) == 0 {
		return nil
	}
	m := make(map[memory.MemoryType]bool, len(types))
	for _, t := range types {
		m[t] = true
	}
	return m
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}
