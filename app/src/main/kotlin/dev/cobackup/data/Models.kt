package dev.cobackup.data

import kotlinx.serialization.Serializable

@Serializable
data class DaemonConfig(
    val excludeCache: Boolean = true,
    val preserveInstaller: Boolean = true,
    val verifyAfterBatch: Boolean = false,
    val notifyOnComplete: Boolean = true,
    val defaultUserId: Int = 0,
    val extraExcludes: List<String> = emptyList(),
)

@Serializable
data class DeviceStatus(
    val ceUnlocked: Boolean = false,
    val wifiConnected: Boolean = false,
    val wifiSsid: String = "",
    val charging: Boolean = false,
    val batteryLevel: Int = 0,
    val activeVpn: Boolean = false,
    val activeVpnPkg: String = "",
)

@Serializable
data class HealthResponse(
    val status: String = "",
    val version: String = "",
    val uptimeSeconds: Long = 0,
    val resticVersion: String = "",
    val wakeLockHeld: Boolean = false,
    val activeJobId: String = "",
    val timezone: String = "",
    val serverTime: String = "",
    val device: DeviceStatus = DeviceStatus(),
)

@Serializable
data class Repo(
    val id: String = "",
    val name: String = "",
    val type: String = "rest", // rest | webdav | s3 | sftp | smb | ftp | local | azure | custom
    val serverUrl: String = "",
    val host: String = "",
    val port: Int = 0,
    val bucket: String = "",
    val region: String = "",
    val share: String = "",
    val domain: String = "",
    val subpath: String = "",
    val username: String = "",
    val localPath: String = "",
    val useTls: Boolean = false,
    val insecureTls: Boolean = false,
    val hasSecret: Boolean = false,
    val createdAt: String = "",
    val updatedAt: String = "",
)

@Serializable
data class RepoUpsertRequest(
    val name: String,
    val type: String,
    val serverUrl: String = "",
    val host: String = "",
    val port: Int = 0,
    val bucket: String = "",
    val region: String = "",
    val share: String = "",
    val domain: String = "",
    val subpath: String = "",
    val username: String = "",
    val restPassword: String = "",
    val privateKey: String = "",
    val repoPassword: String = "",
    val localPath: String = "",
    val useTls: Boolean = false,
    val insecureTls: Boolean = false,
)

@Serializable
data class RepoTestResult(
    val status: String = "error",
    val message: String = "",
    val latencyMs: Long = 0,
    val snapshotCount: Int = 0,
)

@Serializable
data class RepoStats(
    val repoId: String = "",
    val repoSizeBytes: Long = 0,
    val logicalSizeBytes: Long = 0,
    val totalBlobCount: Long = 0,
    val snapshotCount: Int = 0,
    val diskTotalBytes: Long = 0,
    val diskFreeBytes: Long = 0,
    val diskUsedBytes: Long = 0,
    val updatedAt: String = "",
)

@Serializable
data class SnapshotInfo(
    val id: String = "",
    val shortId: String = "",
    val time: String = "",
    val kind: String = "app", // "app" | "module" | "files"
    val packageName: String = "",
    val moduleId: String = "",
    val fileSetId: String = "",
    val appLabel: String = "",
    val versionName: String = "",
    val versionCode: Long = 0,
    val userId: Int = 0,
    val hasApk: Boolean = false,
    val hasExternal: Boolean = false,
    val tags: List<String> = emptyList(),
    val paths: List<String> = emptyList(),
    val parentId: String = "",
    val summaryBytes: Long = 0,
    val dataAddedBytes: Long = 0,
    val isIncremental: Boolean = false,
    val filesCount: Long = 0,
    val hostname: String = "",
)

@Serializable
data class KsuModuleInfo(
    val id: String = "",
    val name: String = "",
    val version: String = "",
    val versionCode: String = "",
    val author: String = "",
    val description: String = "",
    val enabled: Boolean = true,
    val path: String = "",
    val sizeBytes: Long = 0,
)

@Serializable
data class StorageEntry(
    val name: String = "",
    val path: String = "",
    val isDir: Boolean = false,
    val sizeBytes: Long = 0,
    val modTime: Long = 0,
)

@Serializable
data class StorageBrowseResponse(
    val path: String = "",
    val entries: List<StorageEntry> = emptyList(),
)

@Serializable
data class FileBackupTarget(
    val id: String = "",
    val name: String = "",
    val paths: List<String> = emptyList(),
    val excludes: List<String> = emptyList(),
    val createdAt: String = "",
    val updatedAt: String = "",
)

@Serializable
data class BackupRequest(
    val repoId: String,
    val packages: List<String>,
    val appLabels: Map<String, String> = emptyMap(),
    val userId: Int? = null,
    val includeApk: Boolean = true,
    val includeExternal: Boolean = false,
    val excludeCache: Boolean? = null,
    val verifyAfterBatch: Boolean? = null,
    val keepLast: Int = 0,
    val autoPrune: Boolean = false,
    val trigger: String = "manual",
)

@Serializable
data class ModuleBackupRequest(
    val repoId: String,
    val moduleIds: List<String>,
    val trigger: String = "manual",
)

@Serializable
data class ModuleRestoreItem(
    val snapshotId: String,
    val moduleId: String,
    val stageOnly: Boolean = false,
)

@Serializable
data class ModuleRestoreRequest(
    val repoId: String,
    val items: List<ModuleRestoreItem>,
)

@Serializable
data class AdbEnvBackupRequest(
    val repoId: String,
    val label: String = "Root 环境 (/data/adb)",
    val trigger: String = "manual",
)

@Serializable
data class AdbEnvRestoreRequest(
    val repoId: String,
    val snapshotId: String,
)

@Serializable
data class FileBackupRequest(
    val repoId: String,
    val fileSetId: String = "",
    val name: String,
    val paths: List<String>,
    val excludes: List<String> = emptyList(),
    val trigger: String = "manual",
)

@Serializable
data class FileRestoreRequest(
    val repoId: String,
    val snapshotId: String,
    val label: String = "",
    val targetDir: String = "",
)

@Serializable
data class RestoreItem(
    val snapshotId: String,
    val packageName: String,
    val mode: String = "full",
    val userId: Int? = null,
)

@Serializable
data class RestoreRequest(
    val repoId: String,
    val items: List<RestoreItem>,
    val preserveInstaller: Boolean? = null,
)

@Serializable
data class BatchRestoreRequest(
    val repoId: String,
    val appItems: List<RestoreItem> = emptyList(),
    val moduleItems: List<ModuleRestoreItem> = emptyList(),
    val fileItems: List<FileRestoreRequest> = emptyList(),
    val preserveInstaller: Boolean? = null,
)

@Serializable
data class OpIdResponse(
    val opId: String = "",
)

@Serializable
data class SnapshotBatchDeleteRequest(
    val snapshotIds: List<String>,
    val prune: Boolean = false,
)

@Serializable
data class SnapshotBatchDeleteResponse(
    val status: String = "",
    val count: Int = 0,
)

@Serializable
data class CurrentJobEnvelope(
    val job: JobState? = null,
)

@Serializable
data class AppJobResult(
    val packageName: String = "",
    val appLabel: String = "",
    val status: String = "",
    val snapshotId: String = "",
    val dataAdded: Long = 0,
    val totalBytes: Long = 0,
    val durationMs: Long = 0,
    val message: String = "",
)

@Serializable
data class JobState(
    val opId: String = "",
    val kind: String = "",
    val repoId: String = "",
    val status: String = "",
    val phase: String = "",
    val currentIndex: Int = 0,
    val totalCount: Int = 0,
    val currentPkg: String = "",
    val currentLabel: String = "",
    val appPercent: Double = 0.0,
    val overallPercent: Double = 0.0,
    val speedBps: Double = 0.0,
    val bytesDone: Long = 0,
    val bytesTotal: Long = 0,
    val etaSeconds: Long = 0,
    val startedAt: String = "",
    val endedAt: String? = null,
    val succeeded: Int = 0,
    val warnings: Int = 0,
    val failed: Int = 0,
    val skipped: Int = 0,
    val trigger: String = "",
    val error: String = "",
    val results: List<AppJobResult> = emptyList(),
)

@Serializable
data class SSEEvent(
    val type: String = "",
    val timestamp: String = "",
    val job: JobState? = null,
    val level: String = "",
    val message: String = "",
)

@Serializable
data class Schedule(
    val id: String = "",
    val name: String = "",
    val enabled: Boolean = true,
    val repoId: String = "",
    val hour: Int = 3,
    val minute: Int = 0,
    val daysOfWeek: List<Int> = emptyList(),
    val scope: String = "all_user",
    val packages: List<String> = emptyList(),
    val includeApk: Boolean = true,
    val includeExternal: Boolean = false,
    val excludeCache: Boolean = true,
    val requireWifi: Boolean = true,
    val allowedSsids: List<String> = emptyList(),
    val requireCharging: Boolean = false,
    val minBattery: Int = 20,
    val keepLast: Int = 5,
    val autoPrune: Boolean = false,
    val lastRunAt: String? = null,
    val lastStatus: String = "",
    val lastMessage: String = "",
)

@Serializable
data class AuditRecord(
    val opId: String = "",
    val kind: String = "",
    val repoId: String = "",
    val trigger: String = "",
    val status: String = "",
    val startedAt: String = "",
    val endedAt: String = "",
    val total: Int = 0,
    val succeeded: Int = 0,
    val warnings: Int = 0,
    val failed: Int = 0,
    val skipped: Int = 0,
    val error: String = "",
    val results: List<AppJobResult> = emptyList(),
)

@Serializable
data class ErrorResponse(
    val error: String = "",
)

data class InstalledAppInfo(
    val packageName: String,
    val label: String,
    val versionName: String,
    val versionCode: Long,
    val isSystem: Boolean,
    val apkSizeBytes: Long,
    val lastUpdateTime: Long,
)
