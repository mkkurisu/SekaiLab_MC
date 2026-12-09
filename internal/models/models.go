package models

import "time"

type EngineType string

const (
	EnginePaper        EngineType = "paper"
	EnginePurpur       EngineType = "purpur"
	EngineFabric       EngineType = "fabric"
	EngineNeoForge     EngineType = "neoforge"
	EngineVanilla      EngineType = "vanilla"
	EngineBDS          EngineType = "bds"
	EnginePowerNukkitX EngineType = "powernukkitx"
)

type ServerStatus string

const (
	StatusOffline    ServerStatus = "offline"
	StatusInstalling ServerStatus = "installing"
	StatusStarting   ServerStatus = "starting"
	StatusOnline     ServerStatus = "online"
	StatusStopping   ServerStatus = "stopping"
	StatusSleeping   ServerStatus = "sleeping"
	StatusError      ServerStatus = "error"
)

type JVMPreset string

const (
	JVMStandard JVMPreset = "standard"
	JVMAikar    JVMPreset = "aikar"
	JVMZGC      JVMPreset = "zgc"
)

type CrossPlayConfig struct {
	Enabled     bool `json:"enabled"`
	BedrockPort int  `json:"bedrockPort"`
	Floodgate   bool `json:"floodgate"`
	ViaVersion  bool `json:"viaVersion"`
}

type SpawnCoords struct {
	X int `json:"x"`
	Y int `json:"y"`
	Z int `json:"z"`
}

type AutoBackupConfig struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"intervalMinutes"`
	MaxKeep         int  `json:"maxKeep"`
	AnnounceInGame  bool `json:"announceInGame"`
}

type ChatCommandsConfig struct {
	Enabled        bool     `json:"enabled"`
	RequireOP      bool     `json:"requireOp"`
	AllowedPlayers []string `json:"allowedPlayers,omitempty"`
}

type EcoConfig struct {
	Enabled      bool   `json:"enabled"`
	Mode         string `json:"mode"` // "light" or "sleep"
	IdleMinutes  int    `json:"idleMinutes"`
	IdleTickRate int    `json:"idleTickRate"`
	SleepMOTD    string `json:"sleepMotd,omitempty"`
}

type ServerInstance struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	Engine           EngineType          `json:"engine"`
	MCVersion        string              `json:"mcVersion"`
	CrossPlay        CrossPlayConfig     `json:"crossPlay"`
	JavaPort         int                 `json:"javaPort"`
	BedrockPort      int                 `json:"bedrockPort"`
	MemoryMB         int                 `json:"memoryMB"`
	JVMPreset        JVMPreset           `json:"jvmPreset"`
	JavaPath         string              `json:"javaPath,omitempty"`
	AutoRestart      bool                `json:"autoRestart"`
	AutoBackup       AutoBackupConfig    `json:"autoBackup,omitempty"`
	ChatCommands     *ChatCommandsConfig `json:"chatCommands,omitempty"`
	Eco              EcoConfig           `json:"eco,omitempty"`
	OfflineMode      bool                `json:"offlineMode"`
	AllowCustomSkins *bool               `json:"allowCustomSkins"`
	EULAAccepted     bool                `json:"eulaAccepted"`
	CreatedAt        time.Time           `json:"createdAt"`
	Path             string              `json:"path"`
	Status           ServerStatus        `json:"status"`
	ActiveWorld      string              `json:"activeWorld"`
	WorldSeed        string              `json:"worldSeed,omitempty"`
	SpawnCoords      *SpawnCoords        `json:"spawnCoords,omitempty"`
	SpawnBiome       string              `json:"spawnBiome,omitempty"`
	SpawnPinned      bool                `json:"spawnPinned,omitempty"`
	LastError        string              `json:"lastError,omitempty"`
}

// CustomSkinsAllowed returns whether players are allowed to wear custom/third-party skins.
// Defaults to true when nil for backwards compatibility with older server configs.
func (s ServerInstance) CustomSkinsAllowed() bool {
	return s.AllowCustomSkins == nil || *s.AllowCustomSkins
}

// EffectiveChatCommands returns the active chat command settings, defaulting to OP-only enabled when unset.
func (s ServerInstance) EffectiveChatCommands() ChatCommandsConfig {
	if s.ChatCommands == nil {
		return ChatCommandsConfig{Enabled: true, RequireOP: true}
	}
	return *s.ChatCommands
}

type AppConfig struct {
	DataDir                string `json:"dataDir"`
	APIPort                int    `json:"apiPort"`
	BindAddress            string `json:"bindAddress"`
	RemoteEnabled          bool   `json:"remoteEnabled"`
	PairingToken           string `json:"pairingToken"`
	Language               string `json:"language"`
	SystemLanguage         string `json:"systemLanguage,omitempty"`
	ArchiveDir             string `json:"archiveDir,omitempty"`
	JavaPath               string `json:"javaPath,omitempty"`
	PlayitAutoStart        bool   `json:"playitAutoStart"`
	CurseForgeAPIKey       string `json:"curseforgeApiKey,omitempty"`
	P2PTurnEnabled         *bool  `json:"p2pTurnEnabled,omitempty"`
	P2PTurnURL             string `json:"p2pTurnUrl,omitempty"`
	P2PTurnUser            string `json:"p2pTurnUser,omitempty"`
	P2PTurnPass            string `json:"p2pTurnPass,omitempty"`
	CloudflareTurnTokenID  string `json:"cloudflareTurnTokenId,omitempty"`
	CloudflareTurnAPIToken string `json:"cloudflareTurnApiToken,omitempty"`
	BYOVPSHost             string `json:"byoVpsHost,omitempty"`
	BYOVPSPort             int    `json:"byoVpsPort,omitempty"`
	BYOVPSSecret           string `json:"byoVpsSecret,omitempty"`
	Nickname               string `json:"nickname,omitempty"`
	NicknamePrompted       bool   `json:"nicknamePrompted,omitempty"`
}

// TURNRelayEnabled returns whether P2P sessions may automatically fall back to a TURN relay on symmetric NAT.
func (c AppConfig) TURNRelayEnabled() bool {
	return c.P2PTurnEnabled == nil || *c.P2PTurnEnabled
}

type AutoTunnelResult struct {
	Provider       string       `json:"provider"` // "e4mc", "pinggy", "bore"
	NodeID         string       `json:"nodeId,omitempty"`
	LatencyMs      int64        `json:"latencyMs,omitempty"`
	Encrypted      bool         `json:"encrypted,omitempty"`
	JavaAddress    string       `json:"javaAddress,omitempty"`
	BedrockAddress string       `json:"bedrockAddress,omitempty"`
	FallbackReason string       `json:"fallbackReason,omitempty"`
	E4mc           *E4mcState   `json:"e4mc,omitempty"`
	Pinggy         *PinggyState `json:"pinggy,omitempty"`
	Bore           *BoreState   `json:"bore,omitempty"`
}

type ConsoleLine struct {
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	Text      string    `json:"text"`
}

type PlayerInfo struct {
	Name      string    `json:"name"`
	Platform  string    `json:"platform"` // "java" or "bedrock"
	JoinedAt  time.Time `json:"joinedAt"`
}

type ServerMetrics struct {
	ServerID    string       `json:"serverId"`
	Status      ServerStatus `json:"status"`
	CPUPercent  float64      `json:"cpuPercent"`
	MemoryUsedMB float64     `json:"memoryUsedMB"`
	MemoryMaxMB int          `json:"memoryMaxMB"`
	UptimeSec   int64        `json:"uptimeSec"`
	TPS         float64      `json:"tps"`
	PlayerCount int          `json:"playerCount"`
	MaxPlayers  int          `json:"maxPlayers"`
	Players     []PlayerInfo `json:"players"`
	PID         int32        `json:"pid"`
}

type SystemOverview struct {
	OS            string  `json:"os"`
	Arch          string  `json:"arch"`
	PlatformMode  string  `json:"platformMode"` // "desktop", "headless", "android"
	CPUModel      string  `json:"cpuModel"`
	CPUCores      int     `json:"cpuCores"`
	CPUPercent    float64 `json:"cpuPercent"`
	RAMTotalMB    uint64  `json:"ramTotalMB"`
	RAMUsedMB     uint64  `json:"ramUsedMB"`
	RAMFreeMB     uint64  `json:"ramFreeMB"`
	DiskTotalGB   float64 `json:"diskTotalGB"`
	DiskFreeGB    float64 `json:"diskFreeGB"`
	JavaDetected  bool    `json:"javaDetected"`
	JavaVersion    string  `json:"javaVersion"`
	JavaPath       string  `json:"javaPath"`
	LocalIP        string  `json:"localIP"`
	SystemLanguage string  `json:"systemLanguage,omitempty"`
	ArchiveDir     string  `json:"archiveDir,omitempty"`
}

type DepsEnsureStatus struct {
	InProgress   bool   `json:"inProgress"`
	Done         bool   `json:"done"`
	JavaDetected bool   `json:"javaDetected"`
	JavaVersion  string `json:"javaVersion,omitempty"`
	JavaMajor    int    `json:"javaMajor,omitempty"`
	TargetMajor  int    `json:"targetMajor,omitempty"`
	Stage        string `json:"stage,omitempty"`
	Message      string `json:"message,omitempty"`
	Percent      int    `json:"percent"`
	Error        string `json:"error,omitempty"`
}

type EngineDescriptor struct {
	ID                 EngineType `json:"id"`
	Name               string     `json:"name"`
	Edition            string     `json:"edition"` // "java", "bedrock", "hybrid"
	SupportsPlugins    bool       `json:"supportsPlugins"`
	SupportsMods       bool       `json:"supportsMods"`
	SupportsCrossPlay  bool       `json:"supportsCrossPlay"`
	SupportedOnAndroid bool       `json:"supportedOnAndroid"`
	DescriptionTR      string     `json:"descriptionTr"`
	DescriptionEN      string     `json:"descriptionEn"`
}

type ModrinthHit struct {
	ProjectID   string   `json:"project_id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Categories  []string `json:"categories"`
	ProjectType string   `json:"project_type"`
	Downloads   int      `json:"downloads"`
	IconURL     string   `json:"icon_url"`
	Author      string   `json:"author"`
	Versions    []string `json:"versions"`
	Source      string   `json:"source,omitempty"`
	PageURL     string   `json:"page_url,omitempty"`
	DownloadURL string   `json:"download_url,omitempty"`
	External    bool     `json:"external,omitempty"`
}

type ModrinthSearchResult struct {
	Hits      []ModrinthHit `json:"hits"`
	Offset    int           `json:"offset"`
	Limit     int           `json:"limit"`
	TotalHits int           `json:"total_hits"`
}

type ModrinthDependency struct {
	VersionID      string `json:"version_id"`
	ProjectID      string `json:"project_id"`
	DependencyType string `json:"dependency_type"` // "required", "optional", "incompatible", "embedded"
}

type ModrinthFile struct {
	Hashes   map[string]string `json:"hashes"`
	URL      string            `json:"url"`
	Filename string            `json:"filename"`
	Primary  bool              `json:"primary"`
	Size     int64             `json:"size"`
}

type ModrinthVersion struct {
	ID            string               `json:"id"`
	ProjectID     string               `json:"project_id"`
	Name          string               `json:"name"`
	VersionNumber string               `json:"version_number"`
	VersionType   string               `json:"version_type,omitempty"`
	GameVersions  []string             `json:"game_versions"`
	Loaders       []string             `json:"loaders"`
	Files         []ModrinthFile       `json:"files"`
	Dependencies  []ModrinthDependency `json:"dependencies"`
}

type InstalledAddon struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"` // "mod", "plugin", "datapack", "bedrock-resource", "bedrock-behavior", "geyser-pack"
	Enabled     bool      `json:"enabled"`
	SizeBytes   int64     `json:"sizeBytes"`
	ModTime     time.Time `json:"modTime"`
	Path        string    `json:"path"`
	UUID        string    `json:"uuid,omitempty"`
	AddonID     string    `json:"addonId,omitempty"`
	DisplayName string    `json:"displayName,omitempty"`
	Version     string    `json:"version,omitempty"`
	MissingDeps []string  `json:"missingDeps,omitempty"`
	Warnings    []string  `json:"warnings,omitempty"`
}

type AddonInstallResult struct {
	Installed           []string `json:"installed"`
	Dependencies        []string `json:"dependencies,omitempty"`
	MissingDependencies []string `json:"missingDependencies,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
}

type PackInfo struct {
	Filename  string    `json:"filename"`
	Kind      string    `json:"kind"` // "java-resource", "bedrock-pack", "shader-client"
	SHA1      string    `json:"sha1"`
	SizeBytes int64     `json:"sizeBytes"`
	URLPath   string    `json:"urlPath"`
	Applied   bool      `json:"applied"`
	ModTime   time.Time `json:"modTime"`
}

type WorldInfo struct {
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName,omitempty"`
	Edition     string    `json:"edition"` // "java", "bedrock"
	Active      bool      `json:"active"`
	SizeBytes   int64     `json:"sizeBytes"`
	HasNether   bool      `json:"hasNether"`
	HasEnd      bool      `json:"hasEnd"`
	ModTime     time.Time `json:"modTime"`
}

type BackupInfo struct {
	Filename  string    `json:"filename"`
	WorldName string    `json:"worldName"`
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"`
}

type WorldlineNode struct {
	ID              string    `json:"id"`
	ParentID        string    `json:"parentId,omitempty"`
	Name            string    `json:"name"`
	Note            string    `json:"note,omitempty"`
	Divergence      string    `json:"divergence"`
	WorldName       string    `json:"worldName"`
	SnapshotFile    string    `json:"snapshotFile,omitempty"`
	SizeBytes       int64     `json:"sizeBytes"`
	PlaySeconds     int64     `json:"playSeconds,omitempty"`
	HasThumbnail    bool      `json:"hasThumbnail"`
	ThumbnailSource string    `json:"thumbnailSource,omitempty"` // "world_icon", "server_icon", "world_map", "custom", ""
	ThumbnailFile   string    `json:"thumbnailFile,omitempty"`   // internal filename in worldlines/thumbs/
	AccentColor     string    `json:"accentColor,omitempty"`     // "emerald", "violet", "cyan", "amber", "rose"
	X               float64   `json:"x"`
	Y               float64   `json:"y"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type WorldlineGraph struct {
	ServerID     string          `json:"serverId"`
	ActiveNodeID string          `json:"activeNodeId"`
	Nodes        []WorldlineNode `json:"nodes"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

type WorldlineLayoutPoint struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
}

type NetworkDiagnostics struct {
	LocalIP          string `json:"localIP"`
	PublicIP         string `json:"publicIP"`
	RouterExternalIP string `json:"routerExternalIP"`
	UPnPAvailable    bool   `json:"upnpAvailable"`
	BehindCGNAT      bool   `json:"behindCGNAT"`
	Status           string `json:"status"` // "direct_ok", "cgnat_detected", "unknown"
	Recommendation   string `json:"recommendation"`
	E4mcRegion       string `json:"e4mcRegion,omitempty"`
	E4mcPingMs       int64  `json:"e4mcPingMs,omitempty"`
	PinggyPingMs     int64  `json:"pinggyPingMs,omitempty"`
	PlayitPingMs     int64  `json:"playitPingMs,omitempty"`
	PortwarpPingMs   int64  `json:"portwarpPingMs,omitempty"`
	BorePingMs       int64  `json:"borePingMs,omitempty"`
	IPv6Address      string `json:"ipv6Address,omitempty"`
}

type TunnelState struct {
	Installed       bool     `json:"installed"`
	Running         bool     `json:"running"`
	BinaryPath      string   `json:"binaryPath"`
	ClaimURL        string   `json:"claimUrl"`
	ClaimCode       string   `json:"claimCode,omitempty"`
	DashboardURL    string   `json:"dashboardUrl,omitempty"`
	AccountStatus   string   `json:"accountStatus,omitempty"`
	DisabledTunnels int      `json:"disabledTunnels,omitempty"`
	JavaAddress     string   `json:"javaAddress"`
	BedrockAddress  string   `json:"bedrockAddress"`
	Addresses       []string `json:"addresses"`
	Logs            []string `json:"logs"`
	LastError       string   `json:"lastError,omitempty"`
}

type PortwarpTunnelInfo struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	PublicAddr string `json:"publicAddr,omitempty"`
	LocalPort  int    `json:"localPort,omitempty"`
	Status     string `json:"status,omitempty"`
}

type PortwarpState struct {
	Installed      bool                 `json:"installed"`
	Running        bool                 `json:"running"`
	LoggedIn       bool                 `json:"loggedIn"`
	LoggingIn      bool                 `json:"loggingIn,omitempty"`
	Version        string               `json:"version,omitempty"`
	BinaryPath     string               `json:"binaryPath,omitempty"`
	Account        string               `json:"account,omitempty"`
	LoginURL       string               `json:"loginUrl,omitempty"`
	LoginCode      string               `json:"loginCode,omitempty"`
	DashboardURL   string               `json:"dashboardUrl,omitempty"`
	JavaAddress    string               `json:"javaAddress,omitempty"`
	BedrockAddress string               `json:"bedrockAddress,omitempty"`
	Addresses      []string             `json:"addresses,omitempty"`
	Tunnels        []PortwarpTunnelInfo `json:"tunnels,omitempty"`
	Logs           []string             `json:"logs,omitempty"`
	LastError      string               `json:"lastError,omitempty"`
}

type BoreState struct {
	Running    bool   `json:"running"`
	ServerHost string `json:"serverHost"`
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
	Address    string `json:"address"`
	LatencyMs  int64  `json:"latencyMs,omitempty"`
	LastError  string `json:"lastError,omitempty"`
}

type E4mcState struct {
	Running   bool   `json:"running"`
	Region    string `json:"region"`
	RelayHost string `json:"relayHost"`
	LocalPort int    `json:"localPort"`
	Domain    string `json:"domain"`
	LatencyMs int64  `json:"latencyMs"`
	Notice    string `json:"notice,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

type PinggyState struct {
	Running   bool   `json:"running"`
	Region    string `json:"region"`
	Server    string `json:"server"`
	LocalPort int    `json:"localPort"`
	Address   string `json:"address"`
	DirectIP  string `json:"directIp,omitempty"`
	LatencyMs int64  `json:"latencyMs,omitempty"`
	HasToken  bool   `json:"hasToken,omitempty"`
	StartedAt int64  `json:"startedAt,omitempty"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

type P2PPeerInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	RemoteAddr  string `json:"remoteAddr"`
	LatencyMs   int64  `json:"latencyMs"`
	ConnectedAt int64  `json:"connectedAt"`
}

type P2PState struct {
	Running          bool          `json:"running"`
	Mode             string        `json:"mode"`  // "", "host", "join"
	Phase            string        `json:"phase"` // "idle", "discovering", "waiting", "punching", "relaying", "connected", "reconnecting", "error"
	TransportMode    string        `json:"transportMode,omitempty"` // "direct" or "turn-relay"
	RelayServer      string        `json:"relayServer,omitempty"`
	RoomCode         string        `json:"roomCode,omitempty"`
	ServerName       string        `json:"serverName,omitempty"`
	NATType          string        `json:"natType,omitempty"` // "cone", "symmetric", "unknown"
	PublicEndpoint   string        `json:"publicEndpoint,omitempty"`
	LocalJavaPort    int           `json:"localJavaPort,omitempty"`
	LocalBedrockPort int           `json:"localBedrockPort,omitempty"`
	LocalJavaAddr    string        `json:"localJavaAddr,omitempty"`
	LocalBedrockAddr string        `json:"localBedrockAddr,omitempty"`
	WantJava         bool          `json:"wantJava,omitempty"`
	WantBedrock      bool          `json:"wantBedrock,omitempty"`
	PeerCount        int           `json:"peerCount"`
	Peers            []P2PPeerInfo `json:"peers,omitempty"`
	LatencyMs        int64         `json:"latencyMs,omitempty"`
	SignalingStatus  string        `json:"signalingStatus,omitempty"`
	LastError        string        `json:"lastError,omitempty"`
}

type IrohState struct {
	Installed        bool     `json:"installed"`
	Running          bool     `json:"running"`
	Mode             string   `json:"mode"` // "", "host", "join"
	Ticket           string   `json:"ticket,omitempty"`
	RoomCode         string   `json:"roomCode,omitempty"`
	WantJava         bool     `json:"wantJava,omitempty"`
	WantBedrock      bool     `json:"wantBedrock,omitempty"`
	LocalPort        int      `json:"localPort,omitempty"`
	LocalAddr        string   `json:"localAddr,omitempty"`
	LocalBedrockPort int      `json:"localBedrockPort,omitempty"`
	LocalBedrockAddr string   `json:"localBedrockAddr,omitempty"`
	ConnectionMode   string   `json:"connectionMode,omitempty"` // "idle", "direct", "relay", "mixed", "connecting"
	Peers            int      `json:"peers,omitempty"`
	RttMs            *int     `json:"rttMs,omitempty"`
	Reconnecting     bool     `json:"reconnecting,omitempty"`
	ReconnectReason  string   `json:"reconnectReason,omitempty"`
	BinaryPath       string   `json:"binaryPath,omitempty"`
	Logs             []string `json:"logs,omitempty"`
	LastError        string   `json:"lastError,omitempty"`
}

type BYOVPSState struct {
	Running           bool   `json:"running"`
	VPSHost           string `json:"vpsHost,omitempty"`
	ControlPort       int    `json:"controlPort,omitempty"`
	RemoteJavaPort    int    `json:"remoteJavaPort,omitempty"`
	RemoteBedrockPort int    `json:"remoteBedrockPort,omitempty"`
	LocalJavaPort     int    `json:"localJavaPort,omitempty"`
	LocalBedrockPort  int    `json:"localBedrockPort,omitempty"`
	JavaAddress       string `json:"javaAddress,omitempty"`
	BedrockAddress    string `json:"bedrockAddress,omitempty"`
	LatencyMs         int64  `json:"latencyMs,omitempty"`
	LastError         string `json:"lastError,omitempty"`
}

type WSMessage struct {
	Type string `json:"type"` // "console", "history", "status", "metrics", "install_progress", "error"
	Data any    `json:"data"`
}

type CustomSkinInfo struct {
	Name       string    `json:"name"`
	Variant    string    `json:"variant"` // "classic" or "slim"
	TextureURL string    `json:"textureUrl,omitempty"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type CustomSkinsResponse struct {
	Supported    bool              `json:"supported"`
	Mode         string            `json:"mode"` // "skinsrestorer", "bedrock_pack", "unsupported"
	HasPlugin    bool              `json:"hasPlugin"`
	Skins        []CustomSkinInfo  `json:"skins"`
	KnownPlayers []string          `json:"knownPlayers"`
	Assignments  map[string]string `json:"assignments,omitempty"`
}

type OnlineSkinItem struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Author             string `json:"author,omitempty"`
	Source             string `json:"source"` // "skinmc", "ncs", "mcskins", "mskins", "mineskin", "crafty", "player"
	SourceLabel        string `json:"sourceLabel,omitempty"`
	Variant            string `json:"variant"` // "classic" or "slim"
	TextureHash        string `json:"textureHash,omitempty"`
	TextureURL         string `json:"textureUrl,omitempty"`
	DownloadURL        string `json:"downloadUrl,omitempty"`
	PreviewURL         string `json:"previewUrl"`
	FallbackPreviewURL string `json:"fallbackPreviewUrl"`
	PlayersCount       int    `json:"playersCount,omitempty"`
	ViewsCount         int    `json:"viewsCount,omitempty"`
}

type OnlineSkinSearchResponse struct {
	Query   string           `json:"query"`
	Source  string           `json:"source,omitempty"`
	Page    int              `json:"page"`
	HasMore bool             `json:"hasMore"`
	Skins   []OnlineSkinItem `json:"skins"`
}
