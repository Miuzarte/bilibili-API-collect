package main

// ModuleDescriptions maps top-level docs/ directory names to human-readable descriptions.
var ModuleDescriptions = map[string]string{
	"APP_widget":      "APP 挂件与启动页、版本更新接口",
	"activity":        "活动专题与活动列表接口",
	"album":           "相簿（已下线）相关接口",
	"article":         "专栏文章、文集与互动操作接口",
	"audio":           "音频、歌单、音频流与榜单接口",
	"bangumi":         "剧集（番剧、影视）信息、播放流与追番接口",
	"blackroom":       "小黑屋封禁公示与风纪委员众裁接口",
	"broadcast":       "实时广播与视频内广播协议接口",
	"cheese":          "课程信息与课程视频流接口",
	"clientinfo":      "终端网络与基于 IP 的地理位置查询接口",
	"comment":         "评论区明细与评论操作接口",
	"creativecenter":  "创作中心投稿、数据统计、合集管理接口",
	"customerservice": "客服中心消息接口",
	"danmaku":         "视频弹幕（Protobuf/XML）、历史弹幕与操作接口",
	"dynamic":         "动态列表、详情、发布与话题接口",
	"electric":        "充电与包月充电接口",
	"emoji":           "表情与表情包信息及操作接口",
	"fav":             "收藏夹信息、内容与操作接口",
	"garb":            "装扮、主题色与抽奖接口",
	"historytoview":   "历史记录与稍后再看接口",
	"live":            "直播间信息、推拉流、礼物、弹幕与管理接口",
	"login":           "登录认证、个人信息、注销与 Cookie 刷新接口",
	"manga":           "哔哩哔哩漫画查询、签到、下载与积分商城接口",
	"message":         "消息中心通知与私信接口",
	"misc":            "杂项接口（时间戳、buvid、bili_ticket、短链等）",
	"newbie_exam":     "转正答题信息、拉取题目与提交操作接口",
	"note":            "视频笔记列表、详情与操作接口",
	"opus":            "图文详情与空间图文接口",
	"search":          "搜索请求、热搜、默认搜索与搜索建议接口",
	"teenager":        "青少年守护模式接口",
	"user":            "用户信息、关系、空间、勋章与注册接口",
	"video":           "视频信息、播放流、互动、快照、合集与分区接口",
	"video_ranking":   "排行榜、热门视频、最新视频与入站必刷接口",
	"vip":             "大会员信息、大会员中心、签到与操作接口",
	"wallet":          "B 币钱包信息接口",
	"web_widget":      "Web 端挂件、Banner 与顶栏接口",
}

// Endpoint represents a single parsed API operation from a Markdown doc.
type Endpoint struct {
	ID              string // Deterministic unique operationId
	Module          string // Top-level directory under docs/
	DocFile         string // Relative path like docs/video/info.md
	Title           string // Heading title for this endpoint
	Summary         string // Short summary
	Description     string // Full description markdown
	RawURL          string // Full blockquote URL (without annotations)
	Scheme          string // https or http
	Host            string // e.g. api.bilibili.com
	Path            string // e.g. /x/web-interface/view
	Method          string // GET, POST, PUT, DELETE
	Deprecated      bool
	AuthNotes       []string
	RequireCookie   bool
	RequireCSRF     bool
	RequireApp      bool
	RequireWbi      bool
	RefererNote     string
	InlineQuery     map[string]string // Query params extracted directly from blockquote URL
	PathParams      []ParamSpec
	QueryParams     []ParamSpec
	HeaderParams    []ParamSpec
	CookieParams    []ParamSpec
	BodyType        string // application/x-www-form-urlencoded, application/json, multipart/form-data
	BodyParams      []ParamSpec
	ResponseFormat  string                 // JSON, XML, ProtoBuf, Binary, HTML, Image
	ResponseTables  map[string]*TableGroup // key: normalized table target name
	ResponseExample string                 // Sanitized JSON/JSONC example
	ResponseSchema  *SchemaNode            // Built response schema
	CurlExamples    []CurlExample
	Anchor          string
	Status          string
}

// ParamSpec describes a request parameter or body field.
type ParamSpec struct {
	Name        string
	Type        string // raw type from markdown
	Required    bool
	OptionalReq bool // "必要(可选)" or "非必要"
	Description string
	Example     string
	Location    string // path, query, header, cookie, body
}

// TableGroup stores rows of a markdown response table.
type TableGroup struct {
	Name    string
	IsArray bool
	Fields  []TableField
}

// TableField represents a row in a response schema table.
type TableField struct {
	Name     string
	Type     string
	Content  string
	Remark   string
	Nullable bool
}

// SchemaNode is an OpenAPI 3.0.3 schema AST node.
type SchemaNode struct {
	Type        string
	Format      string
	Description string
	Nullable    bool
	Properties  map[string]*SchemaNode
	PropOrder   []string
	Items       *SchemaNode
	Example     any
	Enum        []any
	Ref         string
}

// CurlExample represents a parsed curl invocation from a doc example.
type CurlExample struct {
	Raw          string
	URL          string
	Method       string
	GetWithData  bool
	Headers      map[string]string
	Cookie       string
	QueryParams  [][2]string
	FormParams   [][2]string
	Multipart    [][2]string
	RawBody      string
	HasRawBody   bool
	ContentType  string
}

// OverrideConfig holds verified live statuses and schema/doc metadata overrides.
type OverrideConfig struct {
	Endpoints map[string]EndpointOverride `json:"endpoints"`
}

// EndpointOverride overrides or enriches a parsed endpoint by "METHOD host/path" or operationId.
type EndpointOverride struct {
	Status     string `json:"status,omitempty"`
	Deprecated *bool  `json:"deprecated,omitempty"`
	RequireWbi *bool  `json:"require_wbi,omitempty"`
	Note       string `json:"note,omitempty"`
}

// TestReport is the full output of `openapi test`.
type TestReport struct {
	GeneratedAt string       `json:"generated_at"`
	Summary     TestSummary  `json:"summary"`
	Results     []TestResult `json:"results"`
}

// TestSummary aggregates test counts.
type TestSummary struct {
	TotalEndpoints int            `json:"total_endpoints"`
	SafeReadTotal  int            `json:"safe_read_total"`
	MutatingTotal  int            `json:"mutating_total"`
	Passed         int            `json:"passed"`
	FixedByWbi     int            `json:"fixed_by_wbi"`
	DryProbeAlive  int            `json:"dry_probe_alive"`
	AppAuthReq     int            `json:"app_auth_required"`
	RoleGated      int            `json:"role_gated"`
	TemplateOnly   int            `json:"template_only"`
	LoginOrRisk    int            `json:"login_or_risk"`
	StaleOrParam   int            `json:"stale_or_param"`
	DeadOr404      int            `json:"dead_or_404"`
	NetworkError   int            `json:"network_error"`
	SkippedNonHTTP int            `json:"skipped_non_http"`
	ByCategory     map[string]int `json:"by_category"`
}

// TestResult records the live check outcome for one endpoint (no secrets or PII).
type TestResult struct {
	OperationID  string   `json:"operation_id"`
	Module       string   `json:"module"`
	DocFile      string   `json:"doc_file"`
	Title        string   `json:"title"`
	Method       string   `json:"method"`
	URL          string   `json:"url"`
	SafetyClass  string   `json:"safety_class"` // SAFE_READ or MUTATING_OR_AUTH
	Category     string   `json:"category"`     // passed, fixed_by_wbi, dry_probe_alive, app_auth_required, stale_or_param, dead_or_404, login_or_risk, network_error
	Deprecated   bool     `json:"deprecated"`
	UsedWbi      bool     `json:"used_wbi"`
	NeedsWbi     bool     `json:"needs_wbi"`
	HTTPStatus   int      `json:"http_status"`
	ContentType  string   `json:"content_type,omitempty"`
	BiliCode     *int     `json:"bili_code,omitempty"`
	BiliMessage  string   `json:"bili_message,omitempty"`
	HasData      bool     `json:"has_data"`
	ObservedKeys []string `json:"observed_keys,omitempty"`
	Error        string   `json:"error,omitempty"`
	DurationMs   int64    `json:"duration_ms"`
}
