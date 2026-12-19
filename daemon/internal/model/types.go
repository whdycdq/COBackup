package model

import "time"

const DaemonVersion = "1.1.0"

// Config stores global daemon preferences.
type Config struct {
	ExcludeCache      bool     `json:"excludeCache"`
	PreserveInstaller bool     `json:"preserveInstaller"`
	VerifyAfterBatch  bool     `json:"verifyAfterBatch"`
	NotifyOnComplete  bool     `json:"notifyOnComplete"`
	DefaultUserID     int      `json:"defaultUserId"`
	ExtraExcludes     []string `json:"extraExcludes,omitempty"`
}

func DefaultConfig() Config {
	return Config{
		ExcludeCache:      true,
		PreserveInstaller: true,
		VerifyAfterBatch:  false,
		NotifyOnComplete:  true,
		DefaultUserID:     0,
	}
}

// RepoType defines supported restic backend protocols.
type RepoType string

const (
	RepoTypeREST   RepoType = "rest"
	RepoTypeLocal  RepoType = "local"
	RepoTypeS3     RepoType = "s3"
	RepoTypeWebDAV RepoType = "webdav"
	RepoTypeSFTP   RepoType = "sftp"
	RepoTypeSMB    RepoType = "smb"
	RepoTypeFTP    RepoType = "ftp"
	RepoTypeAzure  RepoType = "azure"
	RepoTypeCustom RepoType = "custom"
)

// Repo holds non-secret repository configuration across all supported protocols.
type Repo struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Type        RepoType  `json:"type"`
	ServerURL   string    `json:"serverUrl,omitempty"`   // REST / WebDAV / S3 endpoint / Custom URI
	Host        string    `json:"host,omitempty"`        // SFTP / SMB / FTP hostname or IP
	Port        int       `json:"port,omitempty"`        // SFTP (22) / SMB (445) / FTP (21)
	Bucket      string    `json:"bucket,omitempty"`      // S3 bucket / Azure container
	Region      string    `json:"region,omitempty"`      // S3 region (optional)
	Share       string    `json:"share,omitempty"`       // SMB share name
	Domain      string    `json:"domain,omitempty"`      // SMB domain/workgroup (optional)
	Subpath     string    `json:"subpath,omitempty"`     // remote subpath/prefix
	Username    string    `json:"username,omitempty"`    // REST/WebDAV/SFTP/SMB/FTP user, S3 AccessKey, Azure Account
	LocalPath   string    `json:"localPath,omitempty"`   // local/OTG directory path
	UseTLS      bool      `json:"useTls,omitempty"`      // FTPS explicit TLS
	InsecureTLS bool      `json:"insecureTls,omitempty"` // skip TLS verify (self-signed NAS certs)
	HasSecret   bool      `json:"hasSecret"`             // computed on read
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RepoUpsertRequest is sent by clients when creating or updating a repository.
type RepoUpsertRequest struct {
	Name         string   `json:"name"`
	Type         RepoType `json:"type"`
	ServerURL    string   `json:"serverUrl,omitempty"`
	Host         string   `json:"host,omitempty"`
	Port         int      `json:"port,omitempty"`
	Bucket       string   `json:"bucket,omitempty"`
	Region       string   `json:"region,omitempty"`
	Share        string   `json:"share,omitempty"`
	Domain       string   `json:"domain,omitempty"`
	Subpath      string   `json:"subpath,omitempty"`
	Username     string   `json:"username,omitempty"`
	RestPassword string   `json:"restPassword,omitempty"` // Protocol password / S3 SecretKey / Azure Key
	PrivateKey   string   `json:"privateKey,omitempty"`   // Optional SSH private key PEM for SFTP
	RepoPassword string   `json:"repoPassword,omitempty"` // Restic encryption password
	LocalPath    string   `json:"localPath,omitempty"`
	UseTLS       bool     `json:"useTls,omitempty"`
	InsecureTLS  bool     `json:"insecureTls,omitempty"`
}

// RepoSecrets holds sensitive passwords/keys stored separately in CE storage (chmod 600).
type RepoSecrets struct {
	RestPassword string `json:"restPassword,omitempty"`
	PrivateKey   string `json:"privateKey,omitempty"`
	RepoPassword string `json:"repoPassword"`
}

// RepoTestStatus distinguishes actionable test outcomes.
type RepoTestStatus string

const (
	RepoTestOK          RepoTestStatus = "ok"
	RepoTestNeedsInit   RepoTestStatus = "needs_init"
	RepoTestAuthFailed  RepoTestStatus = "auth_failed"
	RepoTestUnreachable RepoTestStatus = "unreachable"
	RepoTestError       RepoTestStatus = "error"
)

type RepoTestResult struct {
	Status        RepoTestStatus `json:"status"`
	Message       string         `json:"message"`
	LatencyMs     int64          `json:"latencyMs"`
	SnapshotCount int            `json:"snapshotCount,omitempty"`
}

// RepoStats holds deduplicated repo usage, logical restore size, and optional remote filesystem quota/free space.
type RepoStats struct {
	RepoID           string    `json:"repoId"`
	RepoSizeBytes    uint64    `json:"repoSizeBytes"`    // actual deduplicated bytes on storage (raw-data)
	LogicalSizeBytes uint64    `json:"logicalSizeBytes"` // uncompressed total restore size
	TotalBlobCount   uint64    `json:"totalBlobCount"`
	SnapshotCount    int       `json:"snapshotCount"`
	DiskTotalBytes   uint64    `json:"diskTotalBytes,omitempty"` // remote/local volume total (if supported)
	DiskFreeBytes    uint64    `json:"diskFreeBytes,omitempty"`  // remote/local volume free (if supported)
	DiskUsedBytes    uint64    `json:"diskUsedBytes,omitempty"`  // remote/local volume used (if supported)
	UpdatedAt        time.Time `json:"updatedAt"`
}

// SnapshotInfo represents a parsed COBackup restic snapshot (app, module, or files).
type SnapshotInfo struct {
	ID           string    `json:"id"`
	ShortID      string    `json:"shortId"`
	Time         time.Time `json:"time"`
	Kind         string    `json:"kind"` // "app" | "module" | "files"
	PackageName  string    `json:"packageName,omitempty"`
	ModuleID     string    `json:"moduleId,omitempty"`
	FileSetID    string    `json:"fileSetId,omitempty"`
	AppLabel     string    `json:"appLabel,omitempty"`
	VersionName  string    `json:"versionName,omitempty"`
	VersionCode  int64     `json:"versionCode,omitempty"`
	UserID       int       `json:"userId"`
	HasAPK       bool      `json:"hasApk"`
	HasExternal  bool      `json:"hasExternal"`
	Tags           []string  `json:"tags"`
	Paths          []string  `json:"paths"`
	ParentID       string    `json:"parentId,omitempty"`
	SummaryBytes   uint64    `json:"summaryBytes,omitempty"`
	DataAddedBytes uint64    `json:"dataAddedBytes,omitempty"`
	IsIncremental  bool      `json:"isIncremental,omitempty"`
	FilesCount     uint64    `json:"filesCount,omitempty"`
	Hostname       string    `json:"hostname,omitempty"`
}

// KsuModuleInfo describes an installed KernelSU / Magisk / APatch module.
type KsuModuleInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	VersionCode string `json:"versionCode"`
	Author      string `json:"author"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Path        string `json:"path"`
	SizeBytes   int64  `json:"sizeBytes"`
}

// KsuModuleMetadata is persisted inside each module snapshot at meta/module_<id>.json.
type KsuModuleMetadata struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Version        string    `json:"version"`
	VersionCode    string    `json:"versionCode"`
	Author         string    `json:"author"`
	Description    string    `json:"description"`
	Enabled        bool      `json:"enabled"`
	CompanionPaths []string  `json:"companionPaths,omitempty"`
	BackupTime     time.Time `json:"backupTime"`
}

// StorageEntry represents a file or directory returned by the device storage browser.
type StorageEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	SizeBytes int64  `json:"sizeBytes"`
	ModTime   int64  `json:"modTime"`
}

// FileBackupTarget is a saved reusable directory/file backup set.
type FileBackupTarget struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Paths     []string  `json:"paths"`
	Excludes  []string  `json:"excludes,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AppMetadata is persisted inside each app snapshot at meta/<pkg>.json for faithful restore.
// DBDeltaRecord describes a large SQLite database stored as a 4 KiB page-level differential delta
// against a base snapshot (works identically for plaintext and SQLCipher/WCDB encrypted DBs).
type DBDeltaRecord struct {
	RelPath        string `json:"relPath"`
	BaseSnapshotID string `json:"baseSnapshotId"`
	DeltaFile      string `json:"deltaFile"`
	PageSize       int    `json:"pageSize"`
	FinalSize      int64  `json:"finalSize"`
	FinalSHA256    string `json:"finalSha256"`
	ChangedPages   uint64 `json:"changedPages"`
	TotalPages     uint64 `json:"totalPages"`
	DeltaBytes     int64  `json:"deltaBytes"`
}

type AppMetadata struct {
	PackageName           string            `json:"packageName"`
	AppLabel              string            `json:"appLabel,omitempty"`
	VersionName           string            `json:"versionName,omitempty"`
	VersionCode           int64             `json:"versionCode,omitempty"`
	Installer             string            `json:"installer,omitempty"`
	Enabled               bool              `json:"enabled"`
	UserID                int               `json:"userId"`
	BackupTime            time.Time         `json:"backupTime"`
	APKFiles              []string          `json:"apkFiles,omitempty"`
	RuntimePermissions    map[string]bool   `json:"runtimePermissions,omitempty"`
	AppOps                map[string]string `json:"appOps,omitempty"`
	UIDAppOps             map[string]string `json:"uidAppOps,omitempty"`
	DozeWhitelisted       bool              `json:"dozeWhitelisted"`
	NotificationListeners []string          `json:"notificationListeners,omitempty"`
	AccessibilityServices []string          `json:"accessibilityServices,omitempty"`
	HasExternalData       bool              `json:"hasExternalData"`
	HasExternalObb        bool              `json:"hasExternalObb"`
	HasExternalMedia      bool              `json:"hasExternalMedia"`
	DBDeltas              []DBDeltaRecord   `json:"dbDeltas,omitempty"`
}

// BackupRequest initiates a single or batch app backup job.
type BackupRequest struct {
	RepoID           string            `json:"repoId"`
	Packages         []string          `json:"packages"`
	AppLabels        map[string]string `json:"appLabels,omitempty"`
	UserID           *int              `json:"userId,omitempty"`
	IncludeAPK       bool              `json:"includeApk"`
	IncludeExternal  bool              `json:"includeExternal"`
	ExcludeCache     *bool             `json:"excludeCache,omitempty"`
	VerifyAfterBatch *bool             `json:"verifyAfterBatch,omitempty"`
	KeepLast         int               `json:"keepLast,omitempty"`
	AutoPrune        bool              `json:"autoPrune,omitempty"`
	Trigger          string            `json:"trigger,omitempty"` // "manual" | "schedule:<id>"
}

// ModuleBackupRequest initiates a batch KernelSU module backup job.
type ModuleBackupRequest struct {
	RepoID    string   `json:"repoId"`
	ModuleIDs []string `json:"moduleIds"`
	Trigger   string   `json:"trigger,omitempty"`
}

// ModuleRestoreItem describes one module snapshot to restore.
type ModuleRestoreItem struct {
	SnapshotID string `json:"snapshotId"`
	ModuleID   string `json:"moduleId"`
	StageOnly  bool   `json:"stageOnly,omitempty"` // true -> /data/adb/modules_update/<id>, false -> /data/adb/modules/<id>
}

type ModuleRestoreRequest struct {
	RepoID string              `json:"repoId"`
	Items  []ModuleRestoreItem `json:"items"`
}

type AdbEnvBackupRequest struct {
	RepoID  string `json:"repoId"`
	Label   string `json:"label,omitempty"`
	Trigger string `json:"trigger,omitempty"`
}

type AdbEnvRestoreRequest struct {
	RepoID     string `json:"repoId"`
	SnapshotID string `json:"snapshotId"`
}

// FileBackupRequest initiates a storage directory/file backup job.
type FileBackupRequest struct {
	RepoID    string   `json:"repoId"`
	FileSetID string   `json:"fileSetId,omitempty"`
	Name      string   `json:"name"`
	Paths     []string `json:"paths"`
	Excludes  []string `json:"excludes,omitempty"`
	Trigger   string   `json:"trigger,omitempty"`
}

// FileRestoreRequest restores a storage files snapshot either in-place or to a custom directory.
type FileRestoreRequest struct {
	RepoID     string `json:"repoId"`
	SnapshotID string `json:"snapshotId"`
	Label      string `json:"label,omitempty"`
	TargetDir  string `json:"targetDir,omitempty"` // empty or "/" = restore to original paths
}

// RestoreMode controls which parts of an app snapshot are restored.
type RestoreMode string

const (
	RestoreModeFull     RestoreMode = "full"
	RestoreModeDataOnly RestoreMode = "data_only"
	RestoreModeAPKOnly  RestoreMode = "apk_only"
)

type RestoreItem struct {
	SnapshotID  string      `json:"snapshotId"`
	PackageName string      `json:"packageName"`
	Mode        RestoreMode `json:"mode"`
	UserID      *int        `json:"userId,omitempty"`
}

type RestoreRequest struct {
	RepoID            string        `json:"repoId"`
	Items             []RestoreItem `json:"items"`
	PreserveInstaller *bool         `json:"preserveInstaller,omitempty"`
}

// BatchRestoreRequest restores any combination of apps, KernelSU modules, and storage file snapshots in one background job.
type BatchRestoreRequest struct {
	RepoID            string               `json:"repoId"`
	AppItems          []RestoreItem        `json:"appItems,omitempty"`
	ModuleItems       []ModuleRestoreItem  `json:"moduleItems,omitempty"`
	FileItems         []FileRestoreRequest `json:"fileItems,omitempty"`
	PreserveInstaller *bool                `json:"preserveInstaller,omitempty"`
}

type AppJobResult struct {
	PackageName string `json:"packageName"`
	AppLabel    string `json:"appLabel,omitempty"`
	Status      string `json:"status"` // "ok" | "warn" | "failed" | "skipped" | "cancelled"
	SnapshotID  string `json:"snapshotId,omitempty"`
	DataAdded   uint64 `json:"dataAdded,omitempty"`
	TotalBytes  uint64 `json:"totalBytes,omitempty"`
	DurationMs  int64  `json:"durationMs"`
	Message     string `json:"message,omitempty"`
}

type JobState struct {
	OpID           string         `json:"opId"`
	Kind           string         `json:"kind"` // "backup" | "restore" | "backup_modules" | "restore_modules" | "backup_files" | "restore_files"
	RepoID         string         `json:"repoId"`
	Status         string         `json:"status"` // "running" | "completed" | "completed_with_warnings" | "failed" | "cancelled"
	Phase          string         `json:"phase"`
	CurrentIndex   int            `json:"currentIndex"`
	TotalCount     int            `json:"totalCount"`
	CurrentPkg     string         `json:"currentPkg,omitempty"`
	CurrentLabel   string         `json:"currentLabel,omitempty"`
	AppPercent     float64        `json:"appPercent"`
	OverallPercent float64        `json:"overallPercent"`
	SpeedBps       float64        `json:"speedBps"`
	BytesDone      uint64         `json:"bytesDone"`
	BytesTotal     uint64         `json:"bytesTotal"`
	ETASeconds     int64          `json:"etaSeconds"`
	StartedAt      time.Time      `json:"startedAt"`
	EndedAt        *time.Time     `json:"endedAt,omitempty"`
	Succeeded      int            `json:"succeeded"`
	Warnings       int            `json:"warnings"`
	Failed         int            `json:"failed"`
	Skipped        int            `json:"skipped"`
	Trigger        string         `json:"trigger,omitempty"`
	Error          string         `json:"error,omitempty"`
	Results        []AppJobResult `json:"results,omitempty"`
}

type SSEEvent struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Job       *JobState `json:"job,omitempty"`
	Level     string    `json:"level,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// Schedule defines an automated recurring backup job.
type Schedule struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Enabled         bool       `json:"enabled"`
	RepoID          string     `json:"repoId"`
	Hour            int        `json:"hour"`
	Minute          int        `json:"minute"`
	DaysOfWeek      []int      `json:"daysOfWeek"`
	Scope           string     `json:"scope"` // "all_user" | "include" | "exclude"
	Packages        []string   `json:"packages,omitempty"`
	IncludeAPK      bool       `json:"includeApk"`
	IncludeExternal bool       `json:"includeExternal"`
	ExcludeCache    bool       `json:"excludeCache"`
	RequireWifi     bool       `json:"requireWifi"`
	AllowedSSIDs    []string   `json:"allowedSsids,omitempty"`
	RequireCharging bool       `json:"requireCharging"`
	MinBattery      int        `json:"minBattery"`
	KeepLast        int        `json:"keepLast"`
	AutoPrune       bool       `json:"autoPrune"`
	LastRunAt       *time.Time `json:"lastRunAt,omitempty"`
	LastStatus      string     `json:"lastStatus,omitempty"`
	LastMessage     string     `json:"lastMessage,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

type AuditRecord struct {
	OpID      string         `json:"opId"`
	Kind      string         `json:"kind"`
	RepoID    string         `json:"repoId"`
	Trigger   string         `json:"trigger,omitempty"`
	Status    string         `json:"status"`
	StartedAt time.Time      `json:"startedAt"`
	EndedAt   time.Time      `json:"endedAt"`
	Total     int            `json:"total"`
	Succeeded int            `json:"succeeded"`
	Warnings  int            `json:"warnings"`
	Failed    int            `json:"failed"`
	Skipped   int            `json:"skipped"`
	Error     string         `json:"error,omitempty"`
	Results   []AppJobResult `json:"results,omitempty"`
}

type DeviceStatus struct {
	CEUnlocked    bool   `json:"ceUnlocked"`
	WifiConnected bool   `json:"wifiConnected"`
	WifiSSID      string `json:"wifiSsid,omitempty"`
	Charging      bool   `json:"charging"`
	BatteryLevel  int    `json:"batteryLevel"`
	ActiveVPN     bool   `json:"activeVpn"`
	ActiveVPNPkg  string `json:"activeVpnPkg,omitempty"`
}

type HealthResponse struct {
	Status        string       `json:"status"`
	Version       string       `json:"version"`
	UptimeSeconds int64        `json:"uptimeSeconds"`
	ResticVersion string       `json:"resticVersion"`
	WakeLockHeld  bool         `json:"wakeLockHeld"`
	ActiveJobID   string       `json:"activeJobId,omitempty"`
	Timezone      string       `json:"timezone,omitempty"`
	ServerTime    string       `json:"serverTime,omitempty"`
	Device        DeviceStatus `json:"device"`
}
