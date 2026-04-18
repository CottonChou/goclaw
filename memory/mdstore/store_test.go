package mdstore

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/smallnest/goclaw/memory"
)

// fakeProvider deterministically maps text to a fixed-dim float32 vector.
// Same text → same vector; semantically related texts (sharing substrings)
// produce vectors with higher dot product.
type fakeProvider struct {
	dim int
	mu  sync.Mutex
}

func newFakeProvider(dim int) *fakeProvider { return &fakeProvider{dim: dim} }

func (f *fakeProvider) Dimension() int    { return f.dim }
func (f *fakeProvider) MaxBatchSize() int { return 64 }

func (f *fakeProvider) Embed(text string) ([]float32, error) {
	v := make([]float32, f.dim)
	for i, r := range text {
		v[i%f.dim] += float32((int(r)%17 + 1)) / 16
	}
	// Normalize to unit length so cosine = dot.
	var norm float64
	for _, x := range v {
		norm += float64(x * x)
	}
	if norm > 0 {
		n := float32(1.0 / math.Sqrt(norm))
		for i := range v {
			v[i] *= n
		}
	}
	return v, nil
}

func (f *fakeProvider) EmbedBatch(texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, err := f.Embed(t)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMdStoreEndToEnd(t *testing.T) {
	root := t.TempDir()
	memDir := filepath.Join(root, "memory")
	indexDir := filepath.Join(root, ".memory", "index")

	writeFile(t, filepath.Join(memDir, "MEMORY.md"), `# 长期记忆

## 用户偏好

用户喜欢使用 Go 语言开发。
偏爱 markdown-first 的方案，避免引入 SQLite 这类二进制数据库。

## 技术决策

记忆系统采用 catalog.json 加 embeddings.bin 的 sidecar 索引。
`)

	writeFile(t, filepath.Join(memDir, "2024-02-15.md"), `# 2024-02-15 笔记

今天和团队讨论了存储设计，最终确定不依赖 SQLite。
还顺便聊了 fsnotify 增量索引的方案。
`)

	prov := newFakeProvider(64)
	store, err := New(Config{
		Provider: prov,
		Roots:    []string{memDir},
		IndexDir: indexDir,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.ReindexAll(); err != nil {
		t.Fatalf("ReindexAll: %v", err)
	}
	stats := store.Stats()
	if stats.Files != 2 {
		t.Errorf("expected 2 files indexed, got %d", stats.Files)
	}
	if stats.Chunks < 3 {
		t.Errorf("expected >=3 chunks, got %d", stats.Chunks)
	}

	// Vector search via the memory.Store interface.
	mgr, err := memory.NewMemoryManager(memory.ManagerConfig{
		Store:        store,
		Provider:     prov,
		CacheMaxSize: 100,
	})
	if err != nil {
		t.Fatalf("NewMemoryManager: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	opts := memory.DefaultSearchOptions()
	opts.Hybrid = false
	opts.MinScore = 0
	opts.Limit = 5
	results, err := mgr.Search(ctx, "用户偏好 Go 语言", opts)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one search result")
	}

	// Hybrid search via SearchHybrid (the manager pathway).
	qv, _ := prov.Embed("不依赖 SQLite")
	hybridOpts := opts
	hybridOpts.Hybrid = true
	hybrid, err := store.SearchHybrid("不依赖 SQLite", qv, hybridOpts)
	if err != nil {
		t.Fatalf("SearchHybrid: %v", err)
	}
	if len(hybrid) == 0 {
		t.Fatal("expected hybrid results")
	}

	// Persistence: reopen and the catalog should hydrate.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	store2, err := New(Config{
		Provider: prov,
		Roots:    []string{memDir},
		IndexDir: indexDir,
	})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	stats2 := store2.Stats()
	if stats2.Chunks != stats.Chunks {
		t.Errorf("post-reopen chunks = %d, want %d", stats2.Chunks, stats.Chunks)
	}
	if stats2.VectorsLoaded != stats.VectorsLoaded {
		t.Errorf("post-reopen vectors = %d, want %d", stats2.VectorsLoaded, stats.VectorsLoaded)
	}

	// Incremental: edit a file, IndexFile should pick up the change.
	mp := filepath.Join(memDir, "MEMORY.md")
	writeFile(t, mp, `# 长期记忆 v2

## 重要更新

切换到了纯 markdown-first 架构。
`)
	if err := store2.IndexFile(mp); err != nil {
		t.Fatalf("IndexFile after edit: %v", err)
	}
	if err := store2.Persist(); err != nil {
		t.Fatalf("Persist after edit: %v", err)
	}
	updatedQv, _ := prov.Embed("纯 markdown-first 架构")
	res2, err := store2.Search(updatedQv, memory.SearchOptions{Limit: 3, MinScore: 0})
	if err != nil {
		t.Fatalf("Search after edit: %v", err)
	}
	if len(res2) == 0 {
		t.Fatal("expected results after edit")
	}

	// Remove file: after deletion, no chunks from MEMORY.md should remain.
	if err := store2.RemoveFile(mp); err != nil {
		t.Fatalf("RemoveFile: %v", err)
	}
	all, _ := store2.List(nil)
	for _, ve := range all {
		if ve.Metadata.FilePath == mp {
			t.Errorf("chunk %s should have been removed", ve.ID)
		}
	}
}
