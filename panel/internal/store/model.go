package store

// NathubState 保存 NatHub Web/API 地址配置。
type NathubState struct {
	WebURL    string `json:"web_url"`
	APIURL    string `json:"api_url"`
	UpdatedAt string `json:"updated_at"`
}

// Subscription 代理订阅。
type Subscription struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	NodeCount int    `json:"node_count"`
	UpdatedAt string `json:"updated_at"`
	LastError string `json:"last_error"`
}

// Node 代理节点。字段与契约 3.6 节一致。
type Node struct {
	ID            string   `json:"id"`
	SubscriptionID string `json:"subscription_id"`
	Name          string   `json:"name"`
	Protocol      string   `json:"protocol"`
	Server        string   `json:"server"`
	Port          int      `json:"port"`
	UUID          string   `json:"uuid"`
	Password      string   `json:"password"`
	Method        string   `json:"method"`
	AlterID       int      `json:"alter_id"`
	Security      string   `json:"security"`
	Network       string   `json:"network"`
	TLS           bool     `json:"tls"`
	SNI           string   `json:"sni"`
	Host          string   `json:"host"`
	Path          string   `json:"path"`
	ALPN          []string `json:"alpn"`
	Flow          string   `json:"flow"`
	ServiceName   string   `json:"service_name"`
	AllowInsecure bool     `json:"allow_insecure"`
	RawLink       string   `json:"raw_link"`
	UpdatedAt     string   `json:"updated_at"`
}

// Rule 路由规则。
type Rule struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Value  string `json:"value"`
	Action string `json:"action"`
}

// ProxyState 代理模块持久化状态。
type ProxyState struct {
	Subscriptions []Subscription `json:"subscriptions"`
	Nodes         []Node         `json:"nodes"`
	ActiveNodeID  string         `json:"active_node_id"`
	RoutingMode   string         `json:"routing_mode"`
	Core          string         `json:"core"`
	SocksPort     int            `json:"socks_port"`
	HTTPPort      int            `json:"http_port"`
	Rules         []Rule         `json:"rules"`
}

// Page 个人站点页面。
type Page struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	ContentHTML string `json:"content_html"`
	Published   bool   `json:"published"`
	UpdatedAt   string `json:"updated_at"`
}

// FileMeta 站点静态文件元信息。
type FileMeta struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updated_at"`
}

// SiteState 站点模块持久化状态。
type SiteState struct {
	Pages    []Page     `json:"pages"`
	HomeSlug string     `json:"home_slug"`
	Files    []FileMeta `json:"-"` // 文件列表从磁盘读取，不入库
}

// Playlist 音乐播放列表。
type Playlist struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	TrackIDs  []string `json:"track_ids"`
	UpdatedAt string   `json:"updated_at"`
}

// Radio 网络电台（旧：公网 URL 反代，兼容保留）。
type Radio struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updated_at"`
}

// Station 自建电台：由曲库播放列表驱动，服务端统一时间线连续播报 MP3。
type Station struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"` // "playlists" | "all"
	PlaylistIDs []string `json:"playlist_ids"`
	Mode        string   `json:"mode"` // "sequential" | "random" | "loop"
	Running     bool     `json:"running"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// MusicState 音乐模块持久化状态。
type MusicState struct {
	Playlists []Playlist `json:"playlists"`
	Radios    []Radio    `json:"radios"`
	Stations  []Station  `json:"stations"`
}

// Data data.json 根结构。
type Data struct {
	AdminSalt         string      `json:"admin_salt"`
	AdminPasswordHash string      `json:"admin_password_hash"`
	Nathub            NathubState `json:"nathub"`
	Proxy             ProxyState  `json:"proxy"`
	Site              SiteState   `json:"site"`
	Music             MusicState  `json:"music"`
	OutputMode        string      `json:"output_mode"`
}
