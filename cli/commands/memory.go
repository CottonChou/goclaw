package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/smallnest/goclaw/config"
	"github.com/smallnest/goclaw/memory"
	"github.com/smallnest/goclaw/memory/mdfirst"
	"github.com/spf13/cobra"
)

// MemoryCmd 记忆管理命令
var MemoryCmd = &cobra.Command{
	Use:   "memory",
	Short: "Manage goclaw memory (markdown-first)",
	Long: `View status, (re)index, and search the markdown-first memory store.

The memory store treats *.md files in the workspace as the source of truth.
Embeddings + a small inverted index live in <workspace>/.memory/index/.`,
}

var memoryStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show memory index statistics",
	Run:   runMemoryStatus,
}

var memoryIndexCmd = &cobra.Command{
	Use:   "index",
	Short: "Reindex all markdown files",
	Long:  `Walk every root and rebuild the catalog + embeddings for every .md file that changed.`,
	Run:   runMemoryIndex,
}

var memorySearchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Semantic search over memory",
	Args:  cobra.ExactArgs(1),
	Run:   runMemorySearch,
}

var memoryBackendCmd = &cobra.Command{
	Use:   "backend",
	Short: "Show current memory backend",
	Run:   runMemoryBackend,
}

var (
	memorySearchLimit    int
	memorySearchMinScore float64
	memorySearchHybrid   bool
	memorySearchJSON     bool
)

func init() {
	MemoryCmd.AddCommand(memoryStatusCmd)
	MemoryCmd.AddCommand(memoryIndexCmd)
	MemoryCmd.AddCommand(memorySearchCmd)
	MemoryCmd.AddCommand(memoryBackendCmd)

	memorySearchCmd.Flags().IntVarP(&memorySearchLimit, "limit", "n", 10, "Maximum number of results")
	memorySearchCmd.Flags().Float64Var(&memorySearchMinScore, "min-score", 0.3, "Minimum similarity score (0-1)")
	memorySearchCmd.Flags().BoolVar(&memorySearchHybrid, "hybrid", true, "Combine vector and keyword search")
	memorySearchCmd.Flags().BoolVar(&memorySearchJSON, "json", false, "Output in JSON format")
}

func getWorkspace() (string, error) {
	cfg, err := config.Load("")
	if err == nil && cfg.Workspace.Path != "" {
		return cfg.Workspace.Path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".goclaw", "workspace"), nil
}

// loadMemoryConfig 读取 config.json，把 cfg.Memory 标准化到 mdfirst 后端，
// 并把 OpenAI key 从 models.providers 中回填（若没显式配置 embedding key）。
func loadMemoryConfig(workspace string) (config.MemoryConfig, error) {
	cfg, err := config.Load("")
	if err != nil {
		cfg = &config.Config{}
	}
	mc := cfg.Memory
	mc.Backend = "mdfirst"
	if mc.MdFirst.Embedding.APIKey == "" {
		for _, p := range cfg.Models.Providers {
			if p.APIKey != "" {
				mc.MdFirst.Embedding.APIKey = p.APIKey
				break
			}
		}
	}
	if len(mc.MdFirst.Roots) == 0 {
		mc.MdFirst.Roots = []string{filepath.Join(workspace, "memory")}
	}
	return mc, nil
}

func getSearchManager() (memory.MemorySearchManager, error) {
	workspace, err := getWorkspace()
	if err != nil {
		return nil, err
	}
	mc, err := loadMemoryConfig(workspace)
	if err != nil {
		return nil, err
	}
	return mdfirst.GetSearchManager(mc, workspace)
}

func runMemoryStatus(cmd *cobra.Command, args []string) {
	mgr, err := getSearchManager()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create search manager: %v\n", err)
		os.Exit(1)
	}
	defer mgr.Close()

	status := mgr.GetStatus()

	fmt.Println("Memory Status (markdown-first)")
	fmt.Println("===============================")
	for _, k := range []string{"backend", "index_dir", "file_count", "chunk_count", "vectors", "dimension", "total_count", "cache_size", "watch_enabled"} {
		if v, ok := status[k]; ok {
			fmt.Printf("  %-15s %v\n", k+":", v)
		}
	}
	if roots, ok := status["roots"].([]string); ok && len(roots) > 0 {
		fmt.Println("  roots:")
		for _, r := range roots {
			fmt.Printf("    - %s\n", r)
		}
	}
}

func runMemoryBackend(cmd *cobra.Command, args []string) {
	cfg, err := config.Load("")
	if err != nil {
		fmt.Println("Backend: mdfirst (default)")
		return
	}
	backend := cfg.Memory.Backend
	if backend == "" {
		backend = "mdfirst"
	}
	fmt.Printf("Backend: %s\n", backend)
	if backend == "mdfirst" {
		fmt.Printf("  index_dir: %s\n", cfg.Memory.MdFirst.IndexDir)
		fmt.Printf("  roots:     %v\n", cfg.Memory.MdFirst.Roots)
		fmt.Printf("  watch:     %v\n", cfg.Memory.MdFirst.Watch.Enabled)
	}
}

func runMemoryIndex(cmd *cobra.Command, args []string) {
	workspace, err := getWorkspace()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get workspace: %v\n", err)
		os.Exit(1)
	}
	mc, err := loadMemoryConfig(workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load memory config: %v\n", err)
		os.Exit(1)
	}
	mds, err := mdfirst.New(mc, workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open memory store: %v\n", err)
		os.Exit(1)
	}
	defer mds.Close()

	fmt.Println("Reindexing markdown roots...")
	for _, r := range mc.MdFirst.Roots {
		fmt.Printf("  root: %s\n", r)
	}
	if err := mds.ReindexAll(); err != nil {
		fmt.Fprintf(os.Stderr, "Reindex failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Indexing complete.")
}

func runMemorySearch(cmd *cobra.Command, args []string) {
	query := args[0]
	mgr, err := getSearchManager()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create search manager: %v\n", err)
		os.Exit(1)
	}
	defer mgr.Close()

	ctx := context.Background()
	opts := memory.DefaultSearchOptions()
	opts.Limit = memorySearchLimit
	opts.MinScore = memorySearchMinScore
	opts.Hybrid = memorySearchHybrid

	results, err := mgr.Search(ctx, query, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Search failed: %v\n", err)
		os.Exit(1)
	}
	if memorySearchJSON {
		outputSearchResultsJSON(query, results)
		return
	}
	outputSearchResults(query, results)
}

func outputSearchResultsJSON(query string, results []*memory.SearchResult) {
	data := struct {
		Query   string                 `json:"query"`
		Count   int                    `json:"count"`
		Results []*memory.SearchResult `json:"results"`
	}{Query: query, Count: len(results), Results: results}
	jsonData, _ := json.MarshalIndent(data, "", "  ")
	fmt.Println(string(jsonData))
}

func outputSearchResults(query string, results []*memory.SearchResult) {
	if len(results) == 0 {
		fmt.Printf("No results found for: %s\n", query)
		return
	}
	fmt.Printf("Search Results for: %s\n", query)
	fmt.Printf("Found %d result(s)\n\n", len(results))
	for i, result := range results {
		fmt.Printf("[%d] Score: %.2f (vec=%.2f text=%.2f)\n", i+1, result.Score, result.VectorScore, result.TextScore)
		if result.Source != "" {
			fmt.Printf("    Source: %s\n", result.Source)
		}
		if result.Metadata.FilePath != "" {
			fmt.Printf("    File: %s", result.Metadata.FilePath)
			if result.Metadata.LineNumber > 0 {
				fmt.Printf(":L%d", result.Metadata.LineNumber)
			}
			if result.Metadata.EndLineNumber > 0 && result.Metadata.EndLineNumber != result.Metadata.LineNumber {
				fmt.Printf("-L%d", result.Metadata.EndLineNumber)
			}
			fmt.Println()
		}
		if !result.CreatedAt.IsZero() {
			fmt.Printf("    Created: %s\n", result.CreatedAt.Format(time.RFC3339))
		}
		text := result.Text
		maxLen := 200
		if len(text) > maxLen {
			text = text[:maxLen] + "..."
		}
		fmt.Printf("    Text: %s\n\n", text)
	}
}
