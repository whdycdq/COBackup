package dev.cobackup.ui

import android.app.Application
import androidx.compose.ui.graphics.ImageBitmap
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import dev.cobackup.data.AdbEnvBackupRequest
import dev.cobackup.data.AdbEnvRestoreRequest
import dev.cobackup.data.AppRepository
import dev.cobackup.data.AuditRecord
import dev.cobackup.data.BackupRequest
import dev.cobackup.data.BatchRestoreRequest
import dev.cobackup.data.DaemonClient
import dev.cobackup.data.DaemonConfig
import dev.cobackup.data.FileBackupRequest
import dev.cobackup.data.FileBackupTarget
import dev.cobackup.data.FileRestoreRequest
import dev.cobackup.data.HealthResponse
import dev.cobackup.data.InstalledAppInfo
import dev.cobackup.data.JobState
import dev.cobackup.data.KsuModuleInfo
import dev.cobackup.data.ModuleBackupRequest
import dev.cobackup.data.ModuleRestoreItem
import dev.cobackup.data.ModuleRestoreRequest
import dev.cobackup.data.Repo
import dev.cobackup.data.RepoStats
import dev.cobackup.data.RepoTestResult
import dev.cobackup.data.RepoUpsertRequest
import dev.cobackup.data.RestoreItem
import dev.cobackup.data.RestoreRequest
import dev.cobackup.data.RootBridge
import dev.cobackup.data.Schedule
import dev.cobackup.data.SnapshotInfo
import dev.cobackup.data.StorageEntry
import dev.cobackup.ui.theme.ThemeMode
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

data class UiState(
    val connected: Boolean = false,
    val connecting: Boolean = false,
    val connectionError: String? = null,
    val health: HealthResponse? = null,
    val config: DaemonConfig = DaemonConfig(),
    val repos: List<Repo> = emptyList(),
    val selectedRepoId: String = "",
    val repoTestResults: Map<String, RepoTestResult> = emptyMap(),
    val repoStats: Map<String, RepoStats> = emptyMap(),
    val testingRepoId: String? = null,
    val loadingStatsRepoId: String? = null,
    val snapshots: List<SnapshotInfo> = emptyList(),
    val loadingSnapshots: Boolean = false,
    val schedules: List<Schedule> = emptyList(),
    val auditLogs: List<AuditRecord> = emptyList(),
    val installedApps: List<InstalledAppInfo> = emptyList(),
    val loadingApps: Boolean = true,
    val ksuModules: List<KsuModuleInfo> = emptyList(),
    val loadingModules: Boolean = false,
    val browsePath: String = "/data/media/0",
    val storageEntries: List<StorageEntry> = emptyList(),
    val loadingStorage: Boolean = false,
    val fileTargets: List<FileBackupTarget> = emptyList(),
    val activeJob: JobState? = null,
    val liveLogs: List<String> = emptyList(),
    val themeMode: ThemeMode = ThemeMode.System,
    val dynamicColor: Boolean = false,
    val blurEnabled: Boolean = true,
    val toastMessage: String? = null,
    val toastNonce: Int = 0,
)

class MainViewModel(application: Application) : AndroidViewModel(application) {
    private val client = DaemonClient()
    private val appRepo = AppRepository(application)

    private val _uiState = MutableStateFlow(UiState())
    val uiState: StateFlow<UiState> = _uiState.asStateFlow()

    private var sseJob: Job? = null

    init {
        loadApps()
        connectToDaemon()
    }

    fun setThemeMode(mode: ThemeMode) = _uiState.update { it.copy(themeMode = mode) }
    fun setDynamicColor(enabled: Boolean) = _uiState.update { it.copy(dynamicColor = enabled) }
    fun setBlurEnabled(enabled: Boolean) = _uiState.update { it.copy(blurEnabled = enabled) }
    fun clearToast() = _uiState.update { it.copy(toastMessage = null) }

    fun getCachedIcon(pkg: String): ImageBitmap? = appRepo.getCachedIcon(pkg)
    suspend fun loadAppIcon(pkg: String): ImageBitmap? = appRepo.loadAppIcon(pkg)

    fun loadApps() {
        viewModelScope.launch {
            _uiState.update { it.copy(loadingApps = true) }
            val apps = appRepo.loadInstalledApps()
            _uiState.update { it.copy(installedApps = apps, loadingApps = false) }
        }
    }

    fun connectToDaemon(tryStartService: Boolean = false) {
        viewModelScope.launch {
            _uiState.update { it.copy(connecting = true, connectionError = null) }
            if (tryStartService) {
                RootBridge.startDaemonService()
            }
            val tokenRes = RootBridge.readDaemonToken()
            if (tokenRes.isFailure) {
                val msg = tokenRes.exceptionOrNull()?.message ?: "无法读取守护进程 Token"
                _uiState.update { it.copy(connected = false, connecting = false, connectionError = msg) }
                return@launch
            }
            client.setToken(tokenRes.getOrThrow())
            val healthRes = client.health()
            if (healthRes.isFailure) {
                val msg = healthRes.exceptionOrNull()?.message ?: "无法连接到 backupd (127.0.0.1:41900)"
                _uiState.update { it.copy(connected = false, connecting = false, connectionError = msg) }
                return@launch
            }
            _uiState.update {
                it.copy(
                    connected = true,
                    connecting = false,
                    connectionError = null,
                    health = healthRes.getOrNull(),
                )
            }
            refreshAllData()
            startSSELoop()
        }
    }

    fun refreshAllData() {
        viewModelScope.launch {
            client.health().onSuccess { h -> _uiState.update { it.copy(health = h, connected = true) } }
            client.getConfig().onSuccess { c -> _uiState.update { it.copy(config = c) } }
            client.listRepos().onSuccess { repos ->
                val curSel = _uiState.value.selectedRepoId
                val nextSel = if (repos.any { it.id == curSel }) curSel else repos.firstOrNull()?.id.orEmpty()
                _uiState.update { it.copy(repos = repos, selectedRepoId = nextSel) }
                if (nextSel.isNotBlank()) {
                    loadSnapshots(nextSel)
                    loadRepoStats(nextSel, silent = true)
                }
            }
            client.listModules().onSuccess { mods -> _uiState.update { it.copy(ksuModules = mods) } }
            client.listFileTargets().onSuccess { ft -> _uiState.update { it.copy(fileTargets = ft) } }
            client.listSchedules().onSuccess { list -> _uiState.update { it.copy(schedules = list) } }
            client.listLogs().onSuccess { logs -> _uiState.update { it.copy(auditLogs = logs) } }
            client.currentJob().onSuccess { env ->
                if (env.job != null) _uiState.update { it.copy(activeJob = env.job) }
            }
            browseStorage(_uiState.value.browsePath)
        }
    }

    fun loadModules() {
        viewModelScope.launch {
            _uiState.update { it.copy(loadingModules = true) }
            client.listModules()
                .onSuccess { mods -> _uiState.update { it.copy(ksuModules = mods, loadingModules = false) } }
                .onFailure { err ->
                    _uiState.update { it.copy(loadingModules = false) }
                    notify("读取 KernelSU 模块失败: ${err.message}")
                }
        }
    }

    fun browseStorage(path: String) {
        viewModelScope.launch {
            _uiState.update { it.copy(loadingStorage = true) }
            client.browseStorage(path)
                .onSuccess { resp ->
                    _uiState.update {
                        it.copy(browsePath = resp.path, storageEntries = resp.entries, loadingStorage = false)
                    }
                }
                .onFailure { err ->
                    _uiState.update { it.copy(loadingStorage = false) }
                    notify("浏览目录失败: ${err.message}")
                }
        }
    }

    fun saveFileTarget(name: String, paths: List<String>, excludes: List<String>) {
        viewModelScope.launch {
            client.saveFileTarget(FileBackupTarget(name = name, paths = paths, excludes = excludes))
                .onSuccess {
                    notify("已保存文件备份方案「$name」")
                    client.listFileTargets().onSuccess { list -> _uiState.update { it.copy(fileTargets = list) } }
                }
                .onFailure { notify("保存方案失败: ${it.message}") }
        }
    }

    fun deleteFileTarget(id: String) {
        viewModelScope.launch {
            client.deleteFileTarget(id)
                .onSuccess {
                    notify("已删除文件备份方案")
                    client.listFileTargets().onSuccess { list -> _uiState.update { it.copy(fileTargets = list) } }
                }
                .onFailure { notify("删除失败: ${it.message}") }
        }
    }

    private fun startSSELoop() {
        sseJob?.cancel()
        sseJob = viewModelScope.launch {
            while (isActive && client.hasToken()) {
                var disconnected = false
                client.observeEvents().collect { ev ->
                    when (ev.type) {
                        "snapshot", "progress" -> {
                            ev.job?.let { job -> _uiState.update { it.copy(activeJob = job) } }
                        }
                        "job_finished" -> {
                            ev.job?.let { job ->
                                _uiState.update { it.copy(activeJob = job) }
                                val kindName = when (job.kind) {
                                    "restore" -> "应用恢复"
                                    "restore_batch" -> "批量恢复"
                                    "backup_modules" -> "模块备份"
                                    "restore_modules" -> "模块恢复"
                                    "backup_adb" -> "Root 环境备份"
                                    "restore_adb" -> "Root 环境恢复"
                                    "backup_files" -> "文件备份"
                                    "restore_files" -> "文件恢复"
                                    else -> "应用备份"
                                }
                                notify("$kindName 结束：成功 ${job.succeeded} / 警告 ${job.warnings} / 失败 ${job.failed}")
                            }
                            loadApps()
                            refreshAllData()
                        }
                        "log" -> {
                            val line = "[${ev.level.uppercase()}] ${ev.message}"
                            _uiState.update { it.copy(liveLogs = (it.liveLogs + line).takeLast(200)) }
                        }
                        "sse_disconnected" -> disconnected = true
                    }
                }
                delay(if (disconnected) 2000 else 1500)
            }
        }
    }

    // --- Repos & Space Monitoring ---

    fun selectRepo(repoId: String) {
        _uiState.update { it.copy(selectedRepoId = repoId) }
        loadSnapshots(repoId)
        loadRepoStats(repoId, silent = true)
    }

    fun loadRepoStats(repoId: String, silent: Boolean = false) {
        if (repoId.isBlank()) return
        viewModelScope.launch {
            _uiState.update { it.copy(loadingStatsRepoId = repoId) }
            client.repoStats(repoId)
                .onSuccess { st ->
                    _uiState.update {
                        it.copy(
                            loadingStatsRepoId = null,
                            repoStats = it.repoStats + (repoId to st),
                        )
                    }
                    if (!silent) notify("已更新仓库空间统计")
                }
                .onFailure { err ->
                    _uiState.update { it.copy(loadingStatsRepoId = null) }
                    if (!silent) notify("获取空间统计失败: ${err.message}")
                }
        }
    }

    fun pruneRepo(repoId: String) {
        viewModelScope.launch {
            _uiState.update { it.copy(loadingStatsRepoId = repoId) }
            client.pruneRepo(repoId)
                .onSuccess {
                    notify("仓库 Prune 清理完成")
                    loadRepoStats(repoId, silent = true)
                }
                .onFailure { err ->
                    _uiState.update { it.copy(loadingStatsRepoId = null) }
                    notify("Prune 失败: ${err.message}")
                }
        }
    }

    fun loadSnapshots(repoId: String = _uiState.value.selectedRepoId) {
        if (repoId.isBlank()) return
        viewModelScope.launch {
            _uiState.update { it.copy(loadingSnapshots = true) }
            client.listSnapshots(repoId)
                .onSuccess { snaps -> _uiState.update { it.copy(snapshots = snaps, loadingSnapshots = false) } }
                .onFailure { err ->
                    _uiState.update { it.copy(loadingSnapshots = false) }
                    notify("加载快照失败: ${err.message}")
                }
        }
    }

    fun saveRepo(existingId: String?, req: RepoUpsertRequest, onDone: () -> Unit = {}) {
        viewModelScope.launch {
            val res = if (existingId == null) client.createRepo(req) else client.updateRepo(existingId, req)
            res.onSuccess { repo ->
                notify("仓库「${repo.name}」已保存")
                refreshAllData()
                onDone()
            }.onFailure { err -> notify("保存仓库失败: ${err.message}") }
        }
    }

    fun deleteRepo(id: String) {
        viewModelScope.launch {
            client.deleteRepo(id)
                .onSuccess {
                    notify("已删除仓库")
                    refreshAllData()
                }
                .onFailure { notify("删除失败: ${it.message}") }
        }
    }

    fun testRepo(id: String) {
        viewModelScope.launch {
            _uiState.update { it.copy(testingRepoId = id) }
            client.testRepo(id)
                .onSuccess { res ->
                    _uiState.update {
                        it.copy(testingRepoId = null, repoTestResults = it.repoTestResults + (id to res))
                    }
                    if (res.status == "ok") loadRepoStats(id, silent = true)
                }
                .onFailure { err ->
                    _uiState.update {
                        it.copy(
                            testingRepoId = null,
                            repoTestResults = it.repoTestResults + (id to RepoTestResult("error", err.message ?: "测试失败")),
                        )
                    }
                }
        }
    }

    fun initRepo(id: String) {
        viewModelScope.launch {
            _uiState.update { it.copy(testingRepoId = id) }
            client.initRepo(id)
                .onSuccess {
                    notify("仓库初始化成功！")
                    testRepo(id)
                    loadSnapshots(id)
                }
                .onFailure { err ->
                    _uiState.update { it.copy(testingRepoId = null) }
                    notify("初始化失败: ${err.message}")
                }
        }
    }

    // --- Backup & Restore Jobs ---

    fun startBackup(
        repoId: String,
        apps: List<InstalledAppInfo>,
        includeApk: Boolean,
        includeExternal: Boolean,
        excludeCache: Boolean,
    ) {
        viewModelScope.launch {
            val req = BackupRequest(
                repoId = repoId,
                packages = apps.map { it.packageName },
                appLabels = apps.associate { it.packageName to it.label },
                includeApk = includeApk,
                includeExternal = includeExternal,
                excludeCache = excludeCache,
            )
            client.startBackup(req)
                .onSuccess { notify("已提交应用备份（${apps.size} 个）") }
                .onFailure { notify("启动备份失败: ${it.message}") }
        }
    }

    fun startRestore(repoId: String, items: List<RestoreItem>) {
        viewModelScope.launch {
            client.startRestore(RestoreRequest(repoId = repoId, items = items))
                .onSuccess { notify("已提交应用恢复（${items.size} 项）") }
                .onFailure { notify("启动恢复失败: ${it.message}") }
        }
    }

    fun startModuleBackup(repoId: String, moduleIds: List<String>) {
        viewModelScope.launch {
            client.startModuleBackup(ModuleBackupRequest(repoId = repoId, moduleIds = moduleIds))
                .onSuccess { notify("已提交 KernelSU 模块备份（${moduleIds.size} 个）") }
                .onFailure { notify("启动模块备份失败: ${it.message}") }
        }
    }

    fun startModuleRestore(repoId: String, items: List<ModuleRestoreItem>) {
        viewModelScope.launch {
            client.startModuleRestore(ModuleRestoreRequest(repoId = repoId, items = items))
                .onSuccess { notify("已提交模块恢复（${items.size} 个）") }
                .onFailure { notify("启动模块恢复失败: ${it.message}") }
        }
    }

    fun startAdbEnvBackup(repoId: String) {
        viewModelScope.launch {
            client.startAdbEnvBackup(AdbEnvBackupRequest(repoId = repoId))
                .onSuccess { notify("已提交完整 Root 环境 (/data/adb) 备份") }
                .onFailure { notify("启动 Root 环境备份失败: ${it.message}") }
        }
    }

    fun startAdbEnvRestore(repoId: String, snapshotId: String) {
        viewModelScope.launch {
            client.startAdbEnvRestore(AdbEnvRestoreRequest(repoId = repoId, snapshotId = snapshotId))
                .onSuccess { notify("已提交 Root 环境还原（将先自动生成回滚包）") }
                .onFailure { notify("启动 Root 环境还原失败: ${it.message}") }
        }
    }

    fun startFileBackup(repoId: String, name: String, paths: List<String>, excludes: List<String> = emptyList()) {
        viewModelScope.launch {
            client.startFileBackup(FileBackupRequest(repoId = repoId, name = name, paths = paths, excludes = excludes))
                .onSuccess { notify("已提交文件备份「$name」") }
                .onFailure { notify("启动文件备份失败: ${it.message}") }
        }
    }

    fun startFileRestore(repoId: String, snapshotId: String, label: String, targetDir: String) {
        viewModelScope.launch {
            client.startFileRestore(FileRestoreRequest(repoId = repoId, snapshotId = snapshotId, label = label, targetDir = targetDir))
                .onSuccess { notify("已提交文件恢复任务") }
                .onFailure { notify("启动文件恢复失败: ${it.message}") }
        }
    }

    fun startBatchRestore(
        repoId: String,
        appItems: List<RestoreItem>,
        moduleItems: List<ModuleRestoreItem>,
        fileItems: List<FileRestoreRequest>,
    ) {
        val total = appItems.size + moduleItems.size + fileItems.size
        if (total == 0) return
        viewModelScope.launch {
            // Single-kind shortcuts keep full compatibility even with older daemon versions
            val res = when {
                appItems.isNotEmpty() && moduleItems.isEmpty() && fileItems.isEmpty() ->
                    client.startRestore(RestoreRequest(repoId = repoId, items = appItems))
                moduleItems.isNotEmpty() && appItems.isEmpty() && fileItems.isEmpty() ->
                    client.startModuleRestore(ModuleRestoreRequest(repoId = repoId, items = moduleItems))
                fileItems.size == 1 && appItems.isEmpty() && moduleItems.isEmpty() ->
                    client.startFileRestore(fileItems.first())
                else ->
                    client.startBatchRestore(
                        BatchRestoreRequest(
                            repoId = repoId,
                            appItems = appItems,
                            moduleItems = moduleItems,
                            fileItems = fileItems,
                        ),
                    )
            }
            res.onSuccess { notify("已提交批量恢复任务（共 $total 项）") }
                .onFailure { notify("启动批量恢复失败: ${it.message}") }
        }
    }

    fun deleteSnapshotsBatch(repoId: String, snapIds: List<String>) {
        if (snapIds.isEmpty()) return
        viewModelScope.launch {
            client.deleteSnapshotsBatch(repoId, snapIds, prune = false)
                .onSuccess { resp ->
                    val deletedCount = if (resp.count > 0) resp.count else snapIds.size
                    notify("已批量删除 $deletedCount 份快照")
                    loadSnapshots(repoId)
                    loadRepoStats(repoId, silent = true)
                }
                .onFailure { err ->
                    notify("批量删除失败: ${err.message}")
                    loadSnapshots(repoId)
                }
        }
    }

    fun deleteSnapshot(repoId: String, snapId: String) {
        viewModelScope.launch {
            client.deleteSnapshot(repoId, snapId, prune = false)
                .onSuccess {
                    notify("已删除快照 ${snapId.take(8)}")
                    loadSnapshots(repoId)
                    loadRepoStats(repoId, silent = true)
                }
                .onFailure { notify("删除快照失败: ${it.message}") }
        }
    }

    fun cancelActiveJob() {
        val opId = _uiState.value.activeJob?.opId ?: "current"
        viewModelScope.launch {
            client.cancelJob(opId)
                .onSuccess { notify("正在取消任务...") }
                .onFailure { notify("取消失败: ${it.message}") }
        }
    }

    fun dismissCompletedJobBanner() {
        val cur = _uiState.value.activeJob
        if (cur != null && cur.status != "running") {
            _uiState.update { it.copy(activeJob = null) }
        }
    }

    // --- Schedules ---

    fun saveSchedule(sc: Schedule, onDone: () -> Unit = {}) {
        viewModelScope.launch {
            val res = if (sc.id.isBlank()) client.createSchedule(sc) else client.updateSchedule(sc.id, sc)
            res.onSuccess {
                notify("定时计划「${sc.name}」已保存")
                refreshAllData()
                onDone()
            }.onFailure { notify("保存计划失败: ${it.message}") }
        }
    }

    fun toggleSchedule(sc: Schedule, enabled: Boolean) = saveSchedule(sc.copy(enabled = enabled))

    fun deleteSchedule(id: String) {
        viewModelScope.launch {
            client.deleteSchedule(id)
                .onSuccess {
                    notify("已删除定时计划")
                    refreshAllData()
                }
                .onFailure { notify("删除计划失败: ${it.message}") }
        }
    }

    fun runScheduleNow(id: String) {
        viewModelScope.launch {
            client.runScheduleNow(id)
                .onSuccess { notify("已立即触发计划任务") }
                .onFailure { notify("触发失败: ${it.message}") }
        }
    }

    // --- Config ---

    fun updateConfig(transform: (DaemonConfig) -> DaemonConfig) {
        val next = transform(_uiState.value.config)
        _uiState.update { it.copy(config = next) }
        viewModelScope.launch {
            client.saveConfig(next)
                .onFailure { notify("保存配置失败: ${it.message}") }
        }
    }

    private fun notify(msg: String) {
        _uiState.update { it.copy(toastMessage = msg, toastNonce = it.toastNonce + 1) }
    }
}
