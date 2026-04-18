package mdstore

import (
	"sort"
	"strings"
	"sync"
	"unicode"
)

// ftsIndex is a tiny in-memory inverted index that replaces SQLite FTS5.
//
// Tokenization rules (deliberately simple, mixed Chinese / English):
//   - ASCII letters, digits and underscores form one token (lowercased).
//   - Each Chinese / CJK character is treated as its own token (the same
//     trick FTS5's "unicode61 + tokenchars" does for CJK).
//   - All other runes act as separators.
//
// This isn't as good as a real Chinese segmenter (jieba etc.) but it's
// dependency-free and produces stable scores good enough for hybrid search.
type ftsIndex struct {
	mu sync.RWMutex
	// posting maps token -> docID -> term frequency.
	posting map[string]map[string]int
	// docTokens maps docID -> total tokens (used for length normalization).
	docTokens map[string]int
	// docCount is the total number of indexed documents.
	docCount int
}

func newFTSIndex() *ftsIndex {
	return &ftsIndex{
		posting:   make(map[string]map[string]int),
		docTokens: make(map[string]int),
	}
}

// Add (re)inserts a document into the index. Calling Add with the same docID
// twice replaces the old posting.
func (f *ftsIndex) Add(docID, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeLocked(docID)
	tokens := tokenize(text)
	if len(tokens) == 0 {
		return
	}
	tf := make(map[string]int, len(tokens))
	for _, t := range tokens {
		tf[t]++
	}
	for tok, n := range tf {
		bucket, ok := f.posting[tok]
		if !ok {
			bucket = make(map[string]int)
			f.posting[tok] = bucket
		}
		bucket[docID] = n
	}
	f.docTokens[docID] = len(tokens)
	f.docCount++
}

// Remove drops a document.
func (f *ftsIndex) Remove(docID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeLocked(docID)
}

func (f *ftsIndex) removeLocked(docID string) {
	if _, ok := f.docTokens[docID]; !ok {
		return
	}
	for tok, bucket := range f.posting {
		if _, ok := bucket[docID]; ok {
			delete(bucket, docID)
			if len(bucket) == 0 {
				delete(f.posting, tok)
			}
		}
	}
	delete(f.docTokens, docID)
	f.docCount--
}

// Reset wipes the index.
func (f *ftsIndex) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posting = make(map[string]map[string]int)
	f.docTokens = make(map[string]int)
	f.docCount = 0
}

// FTSResult is one hit produced by the index.
type FTSResult struct {
	DocID string
	Score float64
}

// Search returns docIDs ranked by a TF-IDF-ish score, capped to limit.
//
// Score (per doc):
//
//	sum over query tokens t: tf(t,d) * log( (N+1)/(df(t)+1) )
//
// Then divided by (1 + log(docTokens(d))) for length normalization.
func (f *ftsIndex) Search(query string, limit int) []FTSResult {
	if limit <= 0 {
		limit = 10
	}
	tokens := tokenize(query)
	if len(tokens) == 0 {
		return nil
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.docCount == 0 {
		return nil
	}

	scores := make(map[string]float64)
	N := float64(f.docCount)
	for _, tok := range tokens {
		bucket, ok := f.posting[tok]
		if !ok {
			continue
		}
		df := float64(len(bucket))
		idf := ftsLog((N + 1) / (df + 1))
		for docID, tf := range bucket {
			scores[docID] += float64(tf) * idf
		}
	}
	if len(scores) == 0 {
		return nil
	}

	results := make([]FTSResult, 0, len(scores))
	for docID, s := range scores {
		toks := f.docTokens[docID]
		if toks > 0 {
			s = s / (1 + ftsLog(float64(toks)))
		}
		results = append(results, FTSResult{DocID: docID, Score: s})
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

// ftsLog wraps math.Log with a non-negative guard. Renamed away from "log"
// so it doesn't collide with the standard library "log" package imported
// by sibling files (e.g. watcher.go).
func ftsLog(x float64) float64 {
	if x <= 0 {
		return 0
	}
	return mathLog(x)
}

// tokenize splits text into search tokens following the rules described above.
func tokenize(s string) []string {
	if s == "" {
		return nil
	}
	tokens := make([]string, 0, len(s)/4)
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case isCJK(r):
			flush()
			tokens = append(tokens, string(r))
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return tokens
}

// isCJK reports whether r is in a CJK Unified Ideographs / Hangul / Hiragana /
// Katakana range. Good enough for our purposes.
func isCJK(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF: // CJK Unified
		return true
	case r >= 0x3400 && r <= 0x4DBF: // CJK Ext-A
		return true
	case r >= 0xF900 && r <= 0xFAFF: // CJK Compatibility Ideographs
		return true
	case r >= 0x3040 && r <= 0x309F: // Hiragana
		return true
	case r >= 0x30A0 && r <= 0x30FF: // Katakana
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul Syllables
		return true
	}
	return false
}
