package mdstore

import (
	"strings"
	"testing"
)

func TestChunkerSplitAtH2(t *testing.T) {
	src := []byte(`# Title

intro paragraph

## Section A

content for A first paragraph.

content for A second paragraph.

## Section B

content for B.

### Sub of B

deeper content.

## Section C

last
`)
	cfg := DefaultChunkerConfig()
	cfg.MinChunkChars = 0 // disable merging for split-boundary test
	c := NewChunker(cfg)
	chunks := c.ChunkBytes(src, "/tmp/x.md", "x.md")
	if len(chunks) < 4 {
		t.Fatalf("expected at least 4 chunks, got %d:\n%+v", len(chunks), chunks)
	}
	headings := make([]string, len(chunks))
	for i, ch := range chunks {
		headings[i] = ch.Heading
	}
	wantContains := []string{"Title", "Section A", "Section B", "Section C"}
	for _, w := range wantContains {
		found := false
		for _, h := range headings {
			if strings.Contains(h, w) {
				found = true
			}
		}
		if !found {
			t.Errorf("missing heading %q in %v", w, headings)
		}
	}
}

func TestChunkerNoHeadings(t *testing.T) {
	src := []byte("just one big paragraph without any heading at all.\n")
	c := NewChunker(DefaultChunkerConfig())
	chunks := c.ChunkBytes(src, "/tmp/y.md", "y.md")
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	if !strings.Contains(chunks[0].Content, "one big paragraph") {
		t.Errorf("unexpected content: %q", chunks[0].Content)
	}
}

func TestChunkerLineNumbers(t *testing.T) {
	src := []byte("# H1\n\nfirst body\n\n## H2A\n\nA body\n\n## H2B\n\nB body\n")
	c := NewChunker(DefaultChunkerConfig())
	chunks := c.ChunkBytes(src, "/tmp/z.md", "z.md")
	for _, ch := range chunks {
		if ch.StartLine < 1 || ch.EndLine < ch.StartLine {
			t.Errorf("bad line range for chunk %q: [%d, %d]", ch.Heading, ch.StartLine, ch.EndLine)
		}
	}
}

func TestFTSIndexBasic(t *testing.T) {
	idx := newFTSIndex()
	idx.Add("a", "the quick brown fox jumps over the lazy dog")
	idx.Add("b", "lorem ipsum dolor sit amet")
	idx.Add("c", "the quick blue cat naps")
	r := idx.Search("quick", 5)
	if len(r) != 2 {
		t.Fatalf("expected 2 hits for 'quick', got %d", len(r))
	}
	if r[0].DocID != "a" && r[0].DocID != "c" {
		t.Errorf("unexpected top hit: %s", r[0].DocID)
	}
}

func TestFTSIndexCJK(t *testing.T) {
	idx := newFTSIndex()
	idx.Add("zh1", "今天天气真好我们去爬山")
	idx.Add("zh2", "明天有雨记得带伞")
	r := idx.Search("天气", 5)
	if len(r) == 0 {
		t.Fatal("expected at least 1 hit for '天气'")
	}
	if r[0].DocID != "zh1" {
		t.Errorf("expected zh1 first, got %s", r[0].DocID)
	}
}

func TestFTSIndexRemoveAndReplace(t *testing.T) {
	idx := newFTSIndex()
	idx.Add("a", "alpha beta gamma")
	idx.Add("a", "delta epsilon") // replace
	r := idx.Search("alpha", 5)
	if len(r) != 0 {
		t.Errorf("expected 0 hits for 'alpha' after replace, got %d", len(r))
	}
	r = idx.Search("delta", 5)
	if len(r) != 1 {
		t.Errorf("expected 1 hit for 'delta', got %d", len(r))
	}
	idx.Remove("a")
	r = idx.Search("delta", 5)
	if len(r) != 0 {
		t.Errorf("expected 0 hits after remove, got %d", len(r))
	}
}
