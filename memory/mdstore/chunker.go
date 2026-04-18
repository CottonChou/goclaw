// Package mdstore implements a markdown-first memory store.
//
// Architecture:
//   - Markdown files in the workspace ARE the source of truth.
//   - This package walks them, splits them into chunks, and maintains
//     a sidecar index (catalog.json + embeddings.bin) under .memory/.
//   - When a markdown file is edited (by user or agent), fsnotify
//     triggers an incremental reindex of just that file.
//   - The DB is gone; SQLite is no longer required.
package mdstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Chunk represents a single semantic unit extracted from a markdown file.
//
// A chunk usually corresponds to one H1 / H2 section, optionally split
// further when a section exceeds MaxChunkChars. Heading text from the
// surrounding hierarchy is preserved in HeadingPath to give the embedding
// (and the human reader) extra context.
type Chunk struct {
	// FilePath is the absolute path to the source markdown file.
	FilePath string
	// RelPath is FilePath relative to the chunker root (best-effort, may equal FilePath).
	RelPath string
	// HeadingPath is the chain of headings up to (and including) this chunk's
	// own heading, joined with " > ", e.g. "技术决策 > 选型 > Memory".
	HeadingPath string
	// Heading is just the immediate section title.
	Heading string
	// StartLine is the 1-based line number where this chunk begins.
	StartLine int
	// EndLine is the 1-based line number where this chunk ends (inclusive).
	EndLine int
	// ChunkIdx is the 0-based ordinal of this chunk within the file.
	ChunkIdx int
	// Content is the raw markdown text of this chunk (no rendering).
	Content string
	// Hash is the sha256 of Content; used for incremental indexing.
	Hash string
}

// ID returns the deterministic identifier for this chunk:
//
//	<RelPath>#chunk-<ChunkIdx>
//
// This is stable across re-indexing as long as chunk ordering is stable.
func (c Chunk) ID() string {
	rel := c.RelPath
	if rel == "" {
		rel = c.FilePath
	}
	return fmt.Sprintf("%s#chunk-%d", rel, c.ChunkIdx)
}

// ChunkerConfig controls chunk granularity.
type ChunkerConfig struct {
	// SplitAtHeadingLevel: chunks always end when a heading at this level
	// or shallower starts. Default 2 (split at H1 and H2).
	SplitAtHeadingLevel int
	// MaxChunkChars: if a section exceeds this, it is further split at
	// paragraph boundaries. Default 1500.
	MaxChunkChars int
	// MinChunkChars: chunks shorter than this are merged with the next.
	// Default 80.
	MinChunkChars int
}

// DefaultChunkerConfig returns sane defaults that produce chunks in the
// 200-1500 char range, which fits well within OpenAI text-embedding-3-small.
func DefaultChunkerConfig() ChunkerConfig {
	return ChunkerConfig{
		SplitAtHeadingLevel: 2,
		MaxChunkChars:       1500,
		MinChunkChars:       80,
	}
}

// Chunker splits markdown files into Chunk objects.
type Chunker struct {
	cfg ChunkerConfig
	md  goldmark.Markdown
}

// NewChunker constructs a Chunker.
func NewChunker(cfg ChunkerConfig) *Chunker {
	if cfg.SplitAtHeadingLevel <= 0 {
		cfg.SplitAtHeadingLevel = 2
	}
	if cfg.MaxChunkChars <= 0 {
		cfg.MaxChunkChars = 1500
	}
	if cfg.MinChunkChars < 0 {
		cfg.MinChunkChars = 0
	}
	return &Chunker{
		cfg: cfg,
		md:  goldmark.New(),
	}
}

// ChunkFile reads filePath, parses it, and returns its chunks.
// rootDir is used to compute RelPath; pass "" to leave RelPath equal to FilePath.
func (c *Chunker) ChunkFile(filePath, rootDir string) ([]Chunk, error) {
	src, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filePath, err)
	}
	rel := filePath
	if rootDir != "" {
		if r, err := relPath(rootDir, filePath); err == nil {
			rel = r
		}
	}
	return c.ChunkBytes(src, filePath, rel), nil
}

// ChunkBytes parses src as markdown and emits chunks. filePath / relPath are
// metadata only; src does not need to be on disk.
func (c *Chunker) ChunkBytes(src []byte, filePath, relPath string) []Chunk {
	if len(src) == 0 {
		return nil
	}
	lineOffsets := buildLineOffsets(src)
	reader := text.NewReader(src)
	doc := c.md.Parser().Parse(reader)

	type section struct {
		headingStack []string // active heading stack at start of this section
		heading      string
		startByte    int
		endByte      int
	}

	// First pass: walk top-level blocks, slice into sections at headings.
	var sections []section
	var stack []string

	flush := func(s *section) {
		if s == nil {
			return
		}
		if s.endByte > s.startByte {
			sections = append(sections, *s)
		}
	}

	current := &section{startByte: 0, endByte: 0, headingStack: nil}
	srcLen := len(src)

	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		segs := n.Lines()
		var segStart, segStop int
		if segs != nil && segs.Len() > 0 {
			segStart = segs.At(0).Start
			segStop = segs.At(segs.Len() - 1).Stop
		} else {
			// Headings sometimes have no Lines(); fall back to first child segment.
			segStart, segStop = nodeByteRange(n)
		}
		if segStart < 0 {
			segStart = 0
		}
		if segStop <= 0 || segStop > srcLen {
			segStop = srcLen
		}

		if h, ok := n.(*ast.Heading); ok {
			headingText := extractText(h, src)
			if h.Level <= c.cfg.SplitAtHeadingLevel {
				// Boundary: flush previous section, start new one at this heading.
				flush(current)
				// Pop stack to the level above this heading.
				stack = trimStack(stack, h.Level-1)
				stack = append(stack, headingText)
				current = &section{
					headingStack: cloneStrs(stack),
					heading:      headingText,
					startByte:    segStart,
					endByte:      segStop,
				}
				continue
			}
			// Sub-heading (deeper): just update stack but don't break section.
			stack = trimStack(stack, h.Level-1)
			stack = append(stack, headingText)
			if current.heading == "" {
				current.heading = headingText
				current.headingStack = cloneStrs(stack)
			}
		}

		if current.startByte == 0 && current.endByte == 0 {
			current.startByte = segStart
		}
		if segStop > current.endByte {
			current.endByte = segStop
		}
	}
	flush(current)

	if len(sections) == 0 {
		// File had no headings or only whitespace; treat the whole file as one chunk.
		sections = append(sections, section{
			headingStack: nil,
			heading:      "",
			startByte:    0,
			endByte:      srcLen,
		})
	}

	// Second pass: split oversized sections at paragraph boundaries, merge tiny ones.
	var chunks []Chunk
	idx := 0
	for _, s := range sections {
		raw := strings.TrimSpace(string(src[s.startByte:s.endByte]))
		if raw == "" {
			continue
		}
		pieces := splitOversized(raw, c.cfg.MaxChunkChars)
		for _, piece := range pieces {
			piece = strings.TrimSpace(piece)
			if piece == "" {
				continue
			}
			startLine := byteToLine(lineOffsets, s.startByte)
			endLine := byteToLine(lineOffsets, s.endByte-1)
			chunks = append(chunks, Chunk{
				FilePath:    filePath,
				RelPath:     relPath,
				HeadingPath: strings.Join(s.headingStack, " > "),
				Heading:     s.heading,
				StartLine:   startLine,
				EndLine:     endLine,
				ChunkIdx:    idx,
				Content:     piece,
				Hash:        hashContent(piece),
			})
			idx++
		}
	}

	// Merge tiny adjacent chunks (<MinChunkChars) into the next one.
	if c.cfg.MinChunkChars > 0 && len(chunks) > 1 {
		chunks = mergeTiny(chunks, c.cfg.MinChunkChars)
		// Re-index after merge
		for i := range chunks {
			chunks[i].ChunkIdx = i
		}
	}

	return chunks
}

// ---- helpers ----

func extractText(n ast.Node, src []byte) string {
	var b strings.Builder
	ast.Walk(n, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := node.(*ast.Text); ok {
			b.Write(t.Segment.Value(src))
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

// nodeByteRange returns the [start, stop) byte range covered by a node by
// scanning its children when Lines() is empty (e.g. Heading nodes).
func nodeByteRange(n ast.Node) (int, int) {
	start, stop := -1, -1
	ast.Walk(n, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := node.(*ast.Text); ok {
			if start < 0 || t.Segment.Start < start {
				start = t.Segment.Start
			}
			if t.Segment.Stop > stop {
				stop = t.Segment.Stop
			}
		}
		return ast.WalkContinue, nil
	})
	return start, stop
}

func buildLineOffsets(src []byte) []int {
	offsets := []int{0}
	for i, b := range src {
		if b == '\n' {
			offsets = append(offsets, i+1)
		}
	}
	return offsets
}

// byteToLine returns the 1-based line number containing byte offset off.
func byteToLine(offsets []int, off int) int {
	if off < 0 {
		return 1
	}
	// Binary search
	lo, hi := 0, len(offsets)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		if offsets[mid] <= off {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if hi < 0 {
		return 1
	}
	return hi + 1
}

func trimStack(stack []string, depth int) []string {
	if depth < 0 {
		return stack[:0]
	}
	if depth >= len(stack) {
		return stack
	}
	return stack[:depth]
}

func cloneStrs(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	out := make([]string, len(s))
	copy(out, s)
	return out
}

// splitOversized splits a section into pieces no longer than maxChars by
// breaking at blank-line paragraph boundaries.
func splitOversized(raw string, maxChars int) []string {
	if len(raw) <= maxChars {
		return []string{raw}
	}
	paras := strings.Split(raw, "\n\n")
	var pieces []string
	var cur strings.Builder
	for _, p := range paras {
		if cur.Len() == 0 {
			cur.WriteString(p)
			continue
		}
		if cur.Len()+2+len(p) > maxChars {
			pieces = append(pieces, cur.String())
			cur.Reset()
			cur.WriteString(p)
			continue
		}
		cur.WriteString("\n\n")
		cur.WriteString(p)
	}
	if cur.Len() > 0 {
		pieces = append(pieces, cur.String())
	}
	// Final hard-cut for any single paragraph over maxChars.
	var out []string
	for _, p := range pieces {
		for len(p) > maxChars {
			out = append(out, p[:maxChars])
			p = p[maxChars:]
		}
		out = append(out, p)
	}
	return out
}

func mergeTiny(chunks []Chunk, minChars int) []Chunk {
	if len(chunks) <= 1 {
		return chunks
	}
	merged := make([]Chunk, 0, len(chunks))
	for _, c := range chunks {
		if n := len(merged); n > 0 && len(merged[n-1].Content) < minChars {
			last := &merged[n-1]
			last.Content = last.Content + "\n\n" + c.Content
			if c.EndLine > last.EndLine {
				last.EndLine = c.EndLine
			}
			last.Hash = hashContent(last.Content)
			continue // do NOT also append c
		}
		merged = append(merged, c)
	}
	return merged
}

func hashContent(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func relPath(root, full string) (string, error) {
	root = strings.TrimRight(root, string(os.PathSeparator))
	if !strings.HasPrefix(full, root+string(os.PathSeparator)) && full != root {
		return full, fmt.Errorf("not under root")
	}
	if full == root {
		return "", nil
	}
	return full[len(root)+1:], nil
}
