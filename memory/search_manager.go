package memory

import "context"

// MemorySearchManager 是高层记忆访问入口。
//
// markdown-first 重构后只剩一种实现：mdfirst.SearchManager（位于
// github.com/smallnest/goclaw/memory/mdfirst）。这里只保留接口定义，
// 把构造逻辑放到外层包，避免 memory <-> mdstore 之间的循环依赖。
type MemorySearchManager interface {
	// Search 执行语义搜索。query 为自然语言。
	Search(ctx context.Context, query string, opts SearchOptions) ([]*SearchResult, error)
	// Add 通过 store 直接添加一条记忆。MemoryAddTool 等高层接口
	// 通常先把 markdown 写到磁盘，再调用 IndexFile 做增量索引。
	Add(ctx context.Context, text string, source MemorySource, memType MemoryType, metadata MemoryMetadata) error
	// GetStatus 返回诊断信息（CLI 与状态接口使用）。
	GetStatus() map[string]interface{}
	// Close 释放底层资源。
	Close() error
}
