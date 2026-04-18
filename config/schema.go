package config

import (
	"net/http"
	"time"
)

// Config 是主配置结构
type Config struct {
	Workspace WorkspaceConfig `mapstructure:"workspace" json:"workspace"`
	Agents    AgentsConfig    `mapstructure:"agents" json:"agents"`
	Channels  ChannelsConfig  `mapstructure:"channels" json:"channels"`
	Gateway   GatewayConfig   `mapstructure:"gateway" json:"gateway"`
	Tools     ToolsConfig     `mapstructure:"tools" json:"tools"`
	Approvals ApprovalsConfig `mapstructure:"approvals" json:"approvals"`
	Memory    MemoryConfig    `mapstructure:"memory" json:"memory"`
	// Skills configuration (map[string]interface{} to be parsed by skills package)
	Skills map[string]interface{} `mapstructure:"skills" json:"skills"`
	// Agent 绑定配置
	Bindings []BindingConfig `mapstructure:"bindings" json:"bindings"`
	// Auth configuration (OpenClaw-compatible)
	Auth AuthConfig `mapstructure:"auth" json:"auth"`
	// Models configuration (OpenClaw-compatible)
	Models ModelsConfig `mapstructure:"models" json:"models"`
}

// WorkspaceConfig Workspace 配置
type WorkspaceConfig struct {
	Path string `mapstructure:"path" json:"path"` // Workspace 目录路径，空则使用默认路径
}

// AgentsConfig Agent 配置
type AgentsConfig struct {
	Defaults AgentDefaults `mapstructure:"defaults" json:"defaults"`
	List     []AgentConfig `mapstructure:"list" json:"list"`
}

// AgentDefaults Agent 默认配置
type AgentDefaults struct {
	Model              ModelSelection   `mapstructure:"model" json:"model"`
	MaxIterations      int              `mapstructure:"max_iterations" json:"max_iterations"`
	Temperature        float64          `mapstructure:"temperature" json:"temperature"`
	MaxTokens          int              `mapstructure:"max_tokens" json:"max_tokens"`
	MaxHistoryMessages int              `mapstructure:"max_history_messages" json:"max_history_messages"` // 最大历史消息数量
	Subagents          *SubagentsConfig `mapstructure:"subagents" json:"subagents"`
	Retry              *RetryConfig     `mapstructure:"retry" json:"retry"` // 重试配置
}

// SubagentsConfig 分身配置
type SubagentsConfig struct {
	MaxConcurrent       int    `mapstructure:"max_concurrent" json:"max_concurrent"`
	ArchiveAfterMinutes int    `mapstructure:"archive_after_minutes" json:"archive_after_minutes"`
	Model               string `mapstructure:"model" json:"model"`
	Thinking            string `mapstructure:"thinking" json:"thinking"`
	TimeoutSeconds      int    `mapstructure:"timeout_seconds" json:"timeout_seconds"`
}

// RetryConfig 重试配置
type RetryConfig struct {
	Enabled               bool          `mapstructure:"enabled" json:"enabled"`
	MaxRetries            int           `mapstructure:"max_retries" json:"max_retries"`
	InitialDelay          time.Duration `mapstructure:"initial_delay" json:"initial_delay"`
	MaxDelay              time.Duration `mapstructure:"max_delay" json:"max_delay"`
	BackoffFactor         float64       `mapstructure:"backoff_factor" json:"backoff_factor"`
	RetryableErrors       []string      `mapstructure:"retryable_errors" json:"retryable_errors"`
	ContextOverflowAction string        `mapstructure:"context_overflow_action" json:"context_overflow_action"` // compress, truncate
}

// DefaultRetryConfig 返回默认重试配置
func DefaultRetryConfig() *RetryConfig {
	return &RetryConfig{
		Enabled:               true,
		MaxRetries:            3,
		InitialDelay:          2 * time.Second,
		MaxDelay:              60 * time.Second,
		BackoffFactor:         2.0,
		RetryableErrors:       []string{"auth", "rate_limit", "timeout", "context_overflow", "billing"},
		ContextOverflowAction: "compress",
	}
}

// AgentSubagentConfig 单 Agent 分身配置
type AgentSubagentConfig struct {
	AllowAgents    []string `mapstructure:"allow_agents" json:"allow_agents"` // 允许跨 Agent 创建
	Model          string   `mapstructure:"model" json:"model"`
	Thinking       string   `mapstructure:"thinking" json:"thinking"`
	TimeoutSeconds int      `mapstructure:"timeout_seconds" json:"timeout_seconds"`
	DenyTools      []string `mapstructure:"deny_tools" json:"deny_tools"`
	AllowTools     []string `mapstructure:"allow_tools" json:"allow_tools"`
}

// AgentConfig Agent 配置
type AgentConfig struct {
	ID           string                 `mapstructure:"id" json:"id"`                       // Agent 唯一ID
	Name         string                 `mapstructure:"name" json:"name"`                   // Agent 显示名称
	Default      bool                   `mapstructure:"default" json:"default"`             // 是否为默认Agent
	Model        string                 `mapstructure:"model" json:"model"`                 // 使用的模型
	Workspace    string                 `mapstructure:"workspace" json:"workspace"`         // 独立工作区路径
	Identity     *AgentIdentity         `mapstructure:"identity" json:"identity"`           // Agent 身份配置
	SystemPrompt string                 `mapstructure:"system_prompt" json:"system_prompt"` // 系统提示词
	Metadata     map[string]interface{} `mapstructure:"metadata" json:"metadata"`           // 额外元数据
	Subagents    *AgentSubagentConfig   `mapstructure:"subagents" json:"subagents"`         // 分身配置
}

// AgentIdentity Agent 身份配置
type AgentIdentity struct {
	Name  string `mapstructure:"name" json:"name"`   // 身份名称
	Emoji string `mapstructure:"emoji" json:"emoji"` // 表情符号
}

// BindingConfig Agent 绑定配置
type BindingConfig struct {
	AgentID string       `mapstructure:"agent_id" json:"agent_id"` // Agent ID
	Match   BindingMatch `mapstructure:"match" json:"match"`       // 匹配规则
}

// BindingMatch 绑定匹配规则
type BindingMatch struct {
	Channel   string `mapstructure:"channel" json:"channel"`       // 通道类型
	AccountID string `mapstructure:"account_id" json:"account_id"` // 账号ID
}

// ChannelsConfig 通道配置
type ChannelsConfig struct {
	Telegram    TelegramChannelConfig    `mapstructure:"telegram" json:"telegram"`
	WhatsApp    WhatsAppChannelConfig    `mapstructure:"whatsapp" json:"whatsapp"`
	Feishu      FeishuChannelConfig      `mapstructure:"feishu" json:"feishu"`
	DingTalk    DingTalkChannelConfig    `mapstructure:"dingtalk" json:"dingtalk"`
	QQ          QQChannelConfig          `mapstructure:"qq" json:"qq"`
	WeWork      WeWorkChannelConfig      `mapstructure:"wework" json:"wework"`
	WeWorkWsBot WeWorkWsBotChannelConfig `mapstructure:"weworkwsbot" json:"weworkwsbot"`
	Infoflow    InfoflowChannelConfig    `mapstructure:"infoflow" json:"infoflow"`
	Gotify      GotifyChannelConfig      `mapstructure:"gotify" json:"gotify"`
	Slack       SlackChannelConfig       `mapstructure:"slack" json:"slack"`
	Weixin      WeixinChannelConfig      `mapstructure:"weixin" json:"weixin"`
}

// ChannelAccountConfig 通道账号配置（支持多账号）
type ChannelAccountConfig struct {
	Enabled           bool     `mapstructure:"enabled" json:"enabled"`
	Name              string   `mapstructure:"name" json:"name"`                             // 账号显示名称
	Token             string   `mapstructure:"token" json:"token"`                           // Telegram token / Slack bot token
	AppID             string   `mapstructure:"app_id" json:"app_id"`                         // QQ/Feishu/WeWork app_id
	AppSecret         string   `mapstructure:"app_secret" json:"app_secret"`                 // QQ/Feishu app_secret / Slack signing secret
	CorpID            string   `mapstructure:"corp_id" json:"corp_id"`                       // 企业微信 corp_id
	AgentID           string   `mapstructure:"agent_id" json:"agent_id"`                     // 企业微信 agent_id
	ClientID          string   `mapstructure:"client_id" json:"client_id"`                   // 钉钉 client_id
	ClientSecret      string   `mapstructure:"client_secret" json:"client_secret"`           // 钉钉 client_secret
	BridgeURL         string   `mapstructure:"bridge_url" json:"bridge_url"`                 // WhatsApp bridge url
	WebhookURL        string   `mapstructure:"webhook_url" json:"webhook_url"`               // Infoflow/Feishu webhook url
	AESKey            string   `mapstructure:"aes_key" json:"aes_key"`                       // Infoflow AES key
	EncryptKey        string   `mapstructure:"encrypt_key" json:"encrypt_key"`               // Feishu encrypt key
	VerificationToken string   `mapstructure:"verification_token" json:"verification_token"` // Feishu verification token
	WebhookPort       int      `mapstructure:"webhook_port" json:"webhook_port"`             // Infoflow/Feishu webhook port
	ServerURL         string   `mapstructure:"server_url" json:"server_url"`                 // Gotify server url
	AppToken          string   `mapstructure:"app_token" json:"app_token"`                   // Gotify app token
	Priority          int      `mapstructure:"priority" json:"priority"`                     // Gotify message priority 1-10
	AllowedIDs        []string `mapstructure:"allowed_ids" json:"allowed_ids"`
}

// ChannelTypeAccountConfig 通道类型的多账号配置
type ChannelTypeAccountConfig struct {
	Enabled  bool                            `mapstructure:"enabled" json:"enabled"`
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// TelegramChannelConfig Telegram 通道配置
type TelegramChannelConfig struct {
	Enabled    bool     `mapstructure:"enabled" json:"enabled"`
	Token      string   `mapstructure:"token" json:"token"`
	AllowedIDs []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// WhatsAppChannelConfig WhatsApp 通道配置
type WhatsAppChannelConfig struct {
	Enabled    bool     `mapstructure:"enabled" json:"enabled"`
	BridgeURL  string   `mapstructure:"bridge_url" json:"bridge_url"`
	AllowedIDs []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// FeishuChannelConfig 飞书通道配置
type FeishuChannelConfig struct {
	Enabled           bool     `mapstructure:"enabled" json:"enabled"`
	AppID             string   `mapstructure:"app_id" json:"app_id"`
	AppSecret         string   `mapstructure:"app_secret" json:"app_secret"`
	EncryptKey        string   `mapstructure:"encrypt_key" json:"encrypt_key"`
	VerificationToken string   `mapstructure:"verification_token" json:"verification_token"`
	WebhookPort       int      `mapstructure:"webhook_port" json:"webhook_port"`
	Domain            string   `mapstructure:"domain" json:"domain"`             // 飞书域名 (如: feishu, lark)
	GroupPolicy       string   `mapstructure:"group_policy" json:"group_policy"` // 群聊策略: open, closed, whitelist
	DMPolicy          string   `mapstructure:"dm_policy" json:"dm_policy"`       // 私聊策略: open, pairing, allowlist, closed (默认: pairing)
	AllowedIDs        []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// CronOutputChatID 指定 cron 任务输出的目标聊天 ID（用于接收定时任务的通知）
	CronOutputChatID string `mapstructure:"cron_output_chat_id" json:"cron_output_chat_id"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// QQChannelConfig QQ 通道配置 (QQ 开放平台官方 Bot API)
type QQChannelConfig struct {
	Enabled    bool     `mapstructure:"enabled" json:"enabled"`
	AppID      string   `mapstructure:"app_id" json:"app_id"`           // QQ 机器人 AppID
	AppSecret  string   `mapstructure:"app_secret" json:"app_secret"`   // AppSecret (ClientSecret)
	AllowedIDs []string `mapstructure:"allowed_ids" json:"allowed_ids"` // 允许的用户/群ID列表
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// WeWorkChannelConfig 企业微信通道配置
type WeWorkChannelConfig struct {
	Enabled        bool     `mapstructure:"enabled" json:"enabled"`
	CorpID         string   `mapstructure:"corp_id" json:"corp_id"`
	AgentID        string   `mapstructure:"agent_id" json:"agent_id"`
	Secret         string   `mapstructure:"secret" json:"secret"`
	Token          string   `mapstructure:"token" json:"token"`
	EncodingAESKey string   `mapstructure:"encoding_aes_key" json:"encoding_aes_key"`
	WebhookPort    int      `mapstructure:"webhook_port" json:"webhook_port"`
	AllowedIDs     []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// WeWorkWsBotChannelConfig 企业微信 WebSocket 长连接机器人配置
type WeWorkWsBotChannelConfig struct {
	Enabled        bool        `mapstructure:"enabled" json:"enabled"`
	BotID          string      `mapstructure:"bot_id" json:"bot_id"`
	SecretID       string      `mapstructure:"secret_id" json:"secret_id"`
	URL            string      `mapstructure:"url" json:"url"`                         // WebSocket URL (固定值：wss://openws.work.weixin.qq.com)
	Header         http.Header `mapstructure:"header" json:"header"`                   // 连接头
	Reconnect      bool        `mapstructure:"reconnect" json:"reconnect"`             // 是否自动重连
	ReconnectDelay int         `mapstructure:"reconnect_delay" json:"reconnect_delay"` // 重连延迟，默认 3 秒
	Heartbeat      int         `mapstructure:"heartbeat" json:"heartbeat"`             // 心跳间隔，默认 30 秒
	AllowedIDs     []string    `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// DingTalkChannelConfig 钉钉通道配置
type DingTalkChannelConfig struct {
	Enabled      bool     `mapstructure:"enabled" json:"enabled"`
	ClientID     string   `mapstructure:"client_id" json:"client_id"`
	ClientSecret string   `mapstructure:"secret" json:"secret"`
	AllowedIDs   []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// InfoflowChannelConfig 如流通道配置
type InfoflowChannelConfig struct {
	Enabled     bool     `mapstructure:"enabled" json:"enabled"`
	WebhookURL  string   `mapstructure:"webhook_url" json:"webhook_url"`
	Token       string   `mapstructure:"token" json:"token"`
	AESKey      string   `mapstructure:"aes_key" json:"aes_key"`
	WebhookPort int      `mapstructure:"webhook_port" json:"webhook_port"`
	AllowedIDs  []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// GotifyChannelConfig Gotify 通道配置
type GotifyChannelConfig struct {
	Enabled    bool     `mapstructure:"enabled" json:"enabled"`
	ServerURL  string   `mapstructure:"server_url" json:"server_url"`
	AppToken   string   `mapstructure:"app_token" json:"app_token"`
	Priority   int      `mapstructure:"priority" json:"priority"` // 消息优先级 1-10
	AllowedIDs []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// SlackChannelConfig Slack 通道配置
type SlackChannelConfig struct {
	Enabled       bool     `mapstructure:"enabled" json:"enabled"`
	Token         string   `mapstructure:"token" json:"token"`                   // Bot Token (xoxb-...)
	SigningSecret string   `mapstructure:"signing_secret" json:"signing_secret"` // Signing Secret for verification
	AllowedIDs    []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置（新格式）
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// WeixinChannelConfig 微信通道配置
type WeixinChannelConfig struct {
	Enabled    bool     `mapstructure:"enabled" json:"enabled"`
	BaseURL    string   `mapstructure:"base_url" json:"base_url"`         // API base URL (默认: https://ilinkai.weixin.qq.com)
	CDNBaseURL string   `mapstructure:"cdn_base_url" json:"cdn_base_url"` // CDN base URL (默认: https://novac2c.cdn.weixin.qq.com/c2c)
	AllowedIDs []string `mapstructure:"allowed_ids" json:"allowed_ids"`
	// 多账号配置
	Accounts map[string]ChannelAccountConfig `mapstructure:"accounts" json:"accounts"`
}

// GatewayConfig 网关配置
type GatewayConfig struct {
	Host         string          `mapstructure:"host" json:"host"`
	Port         int             `mapstructure:"port" json:"port"`
	ReadTimeout  time.Duration   `mapstructure:"read_timeout" json:"read_timeout"`
	WriteTimeout time.Duration   `mapstructure:"write_timeout" json:"write_timeout"`
	WebSocket    WebSocketConfig `mapstructure:"websocket" json:"websocket"`
}

// WebSocketConfig WebSocket 配置
type WebSocketConfig struct {
	Host         string        `mapstructure:"host" json:"host"`
	Port         int           `mapstructure:"port" json:"port"`
	Path         string        `mapstructure:"path" json:"path"`
	EnableAuth   bool          `mapstructure:"enable_auth" json:"enable_auth"`
	AuthToken    string        `mapstructure:"auth_token" json:"auth_token"`
	PingInterval time.Duration `mapstructure:"ping_interval" json:"ping_interval"`
	PongTimeout  time.Duration `mapstructure:"pong_timeout" json:"pong_timeout"`
	ReadTimeout  time.Duration `mapstructure:"read_timeout" json:"read_timeout"`
	WriteTimeout time.Duration `mapstructure:"write_timeout" json:"write_timeout"`
}

// ToolsConfig 工具配置
type ToolsConfig struct {
	FileSystem FileSystemToolConfig `mapstructure:"filesystem" json:"filesystem"`
	Shell      ShellToolConfig      `mapstructure:"shell" json:"shell"`
	Web        WebToolConfig        `mapstructure:"web" json:"web"`
	Browser    BrowserToolConfig    `mapstructure:"browser" json:"browser"`
	Cron       CronToolConfig       `mapstructure:"cron" json:"cron"`
}

// FileSystemToolConfig 文件系统工具配置
type FileSystemToolConfig struct {
	AllowedPaths []string `mapstructure:"allowed_paths" json:"allowed_paths"`
	DeniedPaths  []string `mapstructure:"denied_paths" json:"denied_paths"`
}

// ShellToolConfig Shell 工具配置
type ShellToolConfig struct {
	Enabled     bool          `mapstructure:"enabled" json:"enabled"`
	AllowedCmds []string      `mapstructure:"allowed_cmds" json:"allowed_cmds"`
	DeniedCmds  []string      `mapstructure:"denied_cmds" json:"denied_cmds"`
	Timeout     int           `mapstructure:"timeout" json:"timeout"`
	WorkingDir  string        `mapstructure:"working_dir" json:"working_dir"`
	Sandbox     SandboxConfig `mapstructure:"sandbox" json:"sandbox"`
}

// SandboxConfig Docker 沙箱配置
type SandboxConfig struct {
	Enabled    bool   `mapstructure:"enabled" json:"enabled"`
	Image      string `mapstructure:"image" json:"image"`
	Workdir    string `mapstructure:"workdir" json:"workdir"`
	Remove     bool   `mapstructure:"remove" json:"remove"`
	Network    string `mapstructure:"network" json:"network"`
	Privileged bool   `mapstructure:"privileged" json:"privileged"`
}

// WebToolConfig Web 工具配置
type WebToolConfig struct {
	SearchAPIKey string `mapstructure:"search_api_key" json:"search_api_key"`
	SearchEngine string `mapstructure:"search_engine" json:"search_engine"`
	Timeout      int    `mapstructure:"timeout" json:"timeout"`
}

// BrowserToolConfig 浏览器工具配置
type BrowserToolConfig struct {
	Enabled   bool   `mapstructure:"enabled" json:"enabled"`
	Headless  bool   `mapstructure:"headless" json:"headless"`
	Timeout   int    `mapstructure:"timeout" json:"timeout"`
	RelayURL  string `mapstructure:"relay_url" json:"relay_url"`   // OpenClaw relay server URL (e.g., ws://127.0.0.1:18789)
	RelayMode string `mapstructure:"relay_mode" json:"relay_mode"` // Connection mode: "auto", "direct", "relay"
}

// CronToolConfig Cron 工具配置
type CronToolConfig struct {
	Enabled   bool   `mapstructure:"enabled" json:"enabled"`
	StorePath string `mapstructure:"store_path" json:"store_path"`
}

// ApprovalsConfig 审批配置
type ApprovalsConfig struct {
	Behavior  string   `mapstructure:"behavior" json:"behavior"`   // auto, manual, prompt
	Allowlist []string `mapstructure:"allowlist" json:"allowlist"` // 工具允许列表
}

// MemoryConfig 记忆配置（markdown-first，无 SQLite，无 QMD/Node 依赖）
type MemoryConfig struct {
	Backend string         `mapstructure:"backend" json:"backend"` // 仅支持 "mdfirst"
	MdFirst MdFirstConfig  `mapstructure:"mdfirst" json:"mdfirst"`
}

// MdFirstConfig 配置 markdown-first 后端
//
// Markdown 文件本身就是数据；这里只声明扫描根目录、过滤规则、索引存放位置
// 以及增量更新策略。索引（catalog.json + embeddings.bin）放在 IndexDir，
// 即便整体删除，也可以通过 `goclaw memory index` 完整重建。
type MdFirstConfig struct {
	Enabled  bool     `mapstructure:"enabled" json:"enabled"`
	Roots    []string `mapstructure:"roots" json:"roots"`         // 要扫描的目录列表，空则使用 workspace
	Includes []string `mapstructure:"includes" json:"includes"`   // 包含 glob，默认 ["**/*.md"]
	Excludes []string `mapstructure:"excludes" json:"excludes"`   // 排除 glob (按 basename 匹配)
	IndexDir string   `mapstructure:"index_dir" json:"index_dir"` // 索引目录，默认 <workspace>/.memory/index

	// Watch 配置文件监听增量索引
	Watch MdWatchConfig `mapstructure:"watch" json:"watch"`
	// Embedding 配置（OpenAI 兼容）
	Embedding MdEmbeddingConfig `mapstructure:"embedding" json:"embedding"`

	// AutoIndex 控制启动时是否扫描全部文件做一次冷索引
	AutoIndex bool `mapstructure:"auto_index" json:"auto_index"`
}

// MdWatchConfig 监听配置
type MdWatchConfig struct {
	Enabled  bool          `mapstructure:"enabled" json:"enabled"`   // 是否开启 fsnotify
	Debounce time.Duration `mapstructure:"debounce" json:"debounce"` // 默认 500ms
}

// MdEmbeddingConfig embedding 提供方
type MdEmbeddingConfig struct {
	Provider  string `mapstructure:"provider" json:"provider"`     // "openai" | "gemini"
	Model     string `mapstructure:"model" json:"model"`           // 默认 text-embedding-3-small
	APIKey    string `mapstructure:"api_key" json:"api_key"`       // 留空则取 models.providers
	BaseURL   string `mapstructure:"base_url" json:"base_url"`     // 兼容代理
	Dimension int    `mapstructure:"dimension" json:"dimension"`   // 仅记录用，校验
}

// ThreadBindingConfig 线程绑定配置
type ThreadBindingConfig struct {
	Enabled       bool `mapstructure:"enabled" json:"enabled"`                 // 是否启用线程绑定
	SpawnEnabled  bool `mapstructure:"spawn_enabled" json:"spawn_enabled"`     // 是否允许通过 spawn 创建绑定
	IdleTimeoutMs int  `mapstructure:"idle_timeout_ms" json:"idle_timeout_ms"` // 空闲超时 (毫秒)
	MaxAgeMs      int  `mapstructure:"max_age_ms" json:"max_age_ms"`           // 最大存活时间 (毫秒)
}
