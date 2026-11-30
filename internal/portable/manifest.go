package portable

import (
	"time"

	"github.com/mkkurisu/sekailab-mc/internal/models"
)

const (
	// FormatVersion versions the .slsf/.slwp/.sltp container layout for forward/backward compatibility.
	FormatVersion = 1

	ManifestFilename = "sekailab.manifest.json"
)

type PackageType string

const (
	PackageSLSF PackageType = "slsf" // SekaiLab Server File (full portable server)
	PackageSLWP PackageType = "slwp" // SekaiLab World Pack (world + dimension dirs)
	PackageSLTP PackageType = "sltp" // SekaiLab Template Pack (mods/plugins/configs/skins)
)

// ServerSnapshot stores sanitized server configuration inside a portable manifest,
// explicitly omitting machine-specific paths, API keys, and pairing secrets.
type ServerSnapshot struct {
	Name             string                     `json:"name"`
	Engine           models.EngineType          `json:"engine"`
	MCVersion        string                     `json:"mcVersion"`
	CrossPlay        models.CrossPlayConfig     `json:"crossPlay"`
	JavaPort         int                        `json:"javaPort"`
	BedrockPort      int                        `json:"bedrockPort"`
	MemoryMB         int                        `json:"memoryMB"`
	JVMPreset        models.JVMPreset           `json:"jvmPreset"`
	AutoRestart      bool                       `json:"autoRestart"`
	AutoBackup       models.AutoBackupConfig    `json:"autoBackup,omitempty"`
	ChatCommands     *models.ChatCommandsConfig `json:"chatCommands,omitempty"`
	Eco              models.EcoConfig           `json:"eco,omitempty"`
	OfflineMode      bool                       `json:"offlineMode"`
	AllowCustomSkins *bool                      `json:"allowCustomSkins"`
	EULAAccepted     bool                       `json:"eulaAccepted"`
	ActiveWorld      string                     `json:"activeWorld"`
	WorldSeed        string                     `json:"worldSeed,omitempty"`
	SpawnCoords      *models.SpawnCoords        `json:"spawnCoords,omitempty"`
	SpawnBiome       string                     `json:"spawnBiome,omitempty"`
	SpawnPinned      bool                       `json:"spawnPinned,omitempty"`
}

// PackageManifest is embedded at the root of every .slsf / .slwp / .sltp archive container.
type PackageManifest struct {
	FormatVersion   int             `json:"formatVersion"`
	PackageType     PackageType     `json:"packageType"`
	CreatedAt       time.Time       `json:"createdAt"`
	AppVersion      string          `json:"appVersion"`
	SourceOS        string          `json:"sourceOS"`
	SourceArch      string          `json:"sourceArch"`
	Server          *ServerSnapshot `json:"server,omitempty"`
	WorldName        string            `json:"worldName,omitempty"`
	Edition          string            `json:"edition,omitempty"` // "java" or "bedrock"
	HasWorldlines    bool              `json:"hasWorldlines,omitempty"`
	WorldlineFolders map[string]string `json:"worldlineFolders,omitempty"` // nodeID -> top-level folder name inside .slwp
	FileCount        int               `json:"fileCount"`
	TotalBytes       int64             `json:"totalBytes"`
	ExcludedSecrets  bool              `json:"excludedSecrets"`
}

// JobStatus tracks asynchronous streaming compression or extraction progress.
type JobStatus struct {
	ID                string      `json:"id"`
	Kind              string      `json:"kind"`        // "export" | "import"
	PackageType       PackageType `json:"packageType"` // "slsf" | "slwp" | "sltp"
	Phase             string      `json:"phase"`       // "scanning" | "packing" | "extracting" | "finalizing" | "done" | "error"
	Percent           int         `json:"percent"`
	ProcessedBytes    int64       `json:"processedBytes"`
	TotalBytes        int64       `json:"totalBytes"`
	ProcessedFiles    int         `json:"processedFiles"`
	TotalFiles        int         `json:"totalFiles"`
	CurrentFile       string      `json:"currentFile,omitempty"`
	Filename          string      `json:"filename,omitempty"`
	OutputPath        string      `json:"outputPath,omitempty"`
	ServerID          string      `json:"serverId,omitempty"`
	ServerName        string      `json:"serverName,omitempty"`
	EngineAdaptedFrom string      `json:"engineAdaptedFrom,omitempty"`
	EngineAdaptedTo   string      `json:"engineAdaptedTo,omitempty"`
	Warnings          []string    `json:"warnings,omitempty"`
	Error             string      `json:"error,omitempty"`
	Done              bool        `json:"done"`
	UpdatedAt         time.Time   `json:"updatedAt"`
}

func snapshotFromInstance(inst models.ServerInstance) *ServerSnapshot {
	var allowCopy *bool
	if inst.AllowCustomSkins != nil {
		v := *inst.AllowCustomSkins
		allowCopy = &v
	}
	var chatCopy *models.ChatCommandsConfig
	if inst.ChatCommands != nil {
		cc := *inst.ChatCommands
		if len(inst.ChatCommands.AllowedPlayers) > 0 {
			cc.AllowedPlayers = append([]string(nil), inst.ChatCommands.AllowedPlayers...)
		}
		chatCopy = &cc
	}
	var spawnCopy *models.SpawnCoords
	if inst.SpawnCoords != nil {
		sc := *inst.SpawnCoords
		spawnCopy = &sc
	}
	return &ServerSnapshot{
		Name:             inst.Name,
		Engine:           inst.Engine,
		MCVersion:        inst.MCVersion,
		CrossPlay:        inst.CrossPlay,
		JavaPort:         inst.JavaPort,
		BedrockPort:      inst.BedrockPort,
		MemoryMB:         inst.MemoryMB,
		JVMPreset:        inst.JVMPreset,
		AutoRestart:      inst.AutoRestart,
		AutoBackup:       inst.AutoBackup,
		ChatCommands:     chatCopy,
		Eco:              inst.Eco,
		OfflineMode:      inst.OfflineMode,
		AllowCustomSkins: allowCopy,
		EULAAccepted:     inst.EULAAccepted,
		ActiveWorld:      inst.ActiveWorld,
		WorldSeed:        inst.WorldSeed,
		SpawnCoords:      spawnCopy,
		SpawnBiome:       inst.SpawnBiome,
		SpawnPinned:      inst.SpawnPinned,
	}
}
