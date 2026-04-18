package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/smallnest/goclaw/memory"
)

// MemoryTool memory 搜索工具
type MemoryTool struct {
	searchManager memory.MemorySearchManager
	name          string
}

// NewMemoryTool 创建 memory 搜索工具
func NewMemoryTool(searchManager memory.MemorySearchManager) *MemoryTool {
	return &MemoryTool{
		searchManager: searchManager,
		name:          "memory_search",
	}
}

// Name 返回工具名称
func (t *MemoryTool) Name() string {
	return t.name
}

// Description 返回工具描述
func (t *MemoryTool) Description() string {
	return "Search semantic memory for relevant information about past conversations, facts, and context."
}

// Parameters 返回参数定义
func (t *MemoryTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{
				"type":        "string",
				"description": "Search query",
			},
			"limit": map[string]interface{}{
				"type":        "integer",
				"description": "Maximum number of results",
				"default":     6,
			},
		},
		"required": []string{"query"},
	}
}

// Execute 执行工具
func (t *MemoryTool) Execute(ctx context.Context, params map[string]interface{}) (string, error) {
	query, ok := params["query"].(string)
	if !ok {
		return "", fmt.Errorf("query is required and must be a string")
	}

	limit := 6
	if l, ok := params["limit"].(float64); ok {
		limit = int(l)
	}

	opts := memory.DefaultSearchOptions()
	opts.Limit = limit

	results, err := t.searchManager.Search(ctx, query, opts)
	if err != nil {
		return "", fmt.Errorf("memory search failed: %w", err)
	}

	return formatSearchResults(query, results), nil
}

// formatSearchResults 格式化搜索结果
func formatSearchResults(query string, results []*memory.SearchResult) string {
	if len(results) == 0 {
		return fmt.Sprintf("No results found for: %s", query)
	}

	var output string
	output += fmt.Sprintf("Found %d result(s) for: %s\n\n", len(results), query)

	for i, result := range results {
		output += fmt.Sprintf("[%d] Score: %.2f\n", i+1, result.Score)
		if result.Source != "" {
			output += fmt.Sprintf("    Source: %s\n", result.Source)
		}
		if result.Type != "" {
			output += fmt.Sprintf("    Type: %s\n", result.Type)
		}
		if result.Metadata.FilePath != "" {
			output += fmt.Sprintf("    File: %s", result.Metadata.FilePath)
			if result.Metadata.LineNumber > 0 {
				output += fmt.Sprintf(":%d", result.Metadata.LineNumber)
			}
			output += "\n"
		}

		text := result.Text
		maxLen := 300
		if len(text) > maxLen {
			text = text[:maxLen] + "..."
		}
		output += fmt.Sprintf("    Content: %s\n\n", text)
	}

	return output
}

// MemoryAddTool memory 添加工具。
//
// 在 markdown-first 架构中，"添加记忆" 即在 workspace 的 markdown 文件
// 末尾追加一段 Markdown，然后通过 IndexFile 触发该文件的增量重建：
//
//   - source=longterm  → 追加到 <workspace>/memory/MEMORY.md
//   - source=daily     → 追加到 <workspace>/memory/YYYY-MM-DD.md
//   - source=session   → 追加到 <workspace>/memory/sessions/<key>.md
//
// 这样 markdown 始终是 source of truth，同时 search 能立即命中新内容。
type MemoryAddTool struct {
	searchManager memory.MemorySearchManager
	workspace     string
	name          string
}

// MdFirstSearchManager 是一个能从内部触发 IndexFile 的接口；
// memory.MdSearchManager 已实现它。
type MdFirstSearchManager interface {
	memory.MemorySearchManager
	IndexFile(path string) error
}

// NewMemoryAddTool 创建 memory 添加工具。workspace 为 markdown 写入根目录。
func NewMemoryAddTool(searchManager memory.MemorySearchManager, workspace string) *MemoryAddTool {
	return &MemoryAddTool{
		searchManager: searchManager,
		workspace:     workspace,
		name:          "memory_add",
	}
}

// Name 返回工具名称
func (t *MemoryAddTool) Name() string {
	return t.name
}

// Description 返回工具描述
func (t *MemoryAddTool) Description() string {
	return "Append a memory entry to the appropriate markdown file (MEMORY.md / daily / session) and refresh its index."
}

// Parameters 返回参数定义
func (t *MemoryAddTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"text": map[string]interface{}{
				"type":        "string",
				"description": "The text content to store",
			},
			"source": map[string]interface{}{
				"type":        "string",
				"description": "Source of the memory (longterm, session, daily)",
				"default":     "longterm",
			},
			"type": map[string]interface{}{
				"type":        "string",
				"description": "Type of memory (fact, preference, context, conversation)",
				"default":     "fact",
			},
			"heading": map[string]interface{}{
				"type":        "string",
				"description": "Optional H2 heading prefix (e.g. '## 用户偏好')",
			},
		},
		"required": []string{"text"},
	}
}

// Execute 执行工具
func (t *MemoryAddTool) Execute(ctx context.Context, params map[string]interface{}) (string, error) {
	text, ok := params["text"].(string)
	if !ok || strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("text is required and must be a non-empty string")
	}

	sourceStr := "longterm"
	if s, ok := params["source"].(string); ok && s != "" {
		sourceStr = s
	}
	heading := ""
	if h, ok := params["heading"].(string); ok {
		heading = strings.TrimSpace(h)
	}

	block := buildMarkdownBlock(heading, text)

	source := memory.MemorySource(sourceStr)
	var targetPath string
	switch source {
	case memory.MemorySourceLongTerm:
		targetPath = filepath.Join(t.workspace, "memory", "MEMORY.md")
	case memory.MemorySourceDaily:
		today := time.Now().Format("2006-01-02")
		targetPath = filepath.Join(t.workspace, "memory", today+".md")
	case memory.MemorySourceSession:
		targetPath = filepath.Join(t.workspace, "memory", "sessions", "session.md")
	default:
		return "", fmt.Errorf("unknown source: %s", sourceStr)
	}
	if err := appendMarkdownBlock(targetPath, block); err != nil {
		return "", fmt.Errorf("append %s: %w", targetPath, err)
	}

	if mds, ok := t.searchManager.(MdFirstSearchManager); ok {
		if err := mds.IndexFile(targetPath); err != nil {
			return "", fmt.Errorf("indexed write to %s succeeded but reindex failed: %w", targetPath, err)
		}
		return fmt.Sprintf("Memory appended to %s and reindexed.", targetPath), nil
	}
	return fmt.Sprintf("Memory appended to %s (no incremental reindex).", targetPath), nil
}

// appendMarkdownBlock atomically appends a block to a markdown file, creating
// the parent directory + file as needed. A blank line is inserted between
// existing content and the new block so headings stay parseable.
func appendMarkdownBlock(path, block string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		if _, err := f.WriteString("\n\n"); err != nil {
			return err
		}
	}
	_, err = f.WriteString(block)
	return err
}

func buildMarkdownBlock(heading, text string) string {
	var b strings.Builder
	if heading != "" {
		if !strings.HasPrefix(heading, "#") {
			heading = "## " + heading
		}
		b.WriteString(heading)
		b.WriteString("\n\n")
	} else {
		b.WriteString(fmt.Sprintf("## %s\n\n", time.Now().Format("2006-01-02 15:04")))
	}
	b.WriteString(strings.TrimSpace(text))
	b.WriteString("\n")
	return b.String()
}
