package dev.cobackup.ui.apps

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Apps
import androidx.compose.material.icons.rounded.ArrowDownward
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.Backup
import androidx.compose.material.icons.rounded.BookmarkAdd
import androidx.compose.material.icons.rounded.CloudUpload
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.Extension
import androidx.compose.material.icons.rounded.Folder
import androidx.compose.material.icons.rounded.InsertDriveFile
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Security
import androidx.compose.material.icons.rounded.WarningAmber
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.itos.coui.layout.Scaffold as CouiScaffold
import com.itos.coui.shape.CouiShape
import com.itos.coui.theme.CouiTheme
import com.itos.coui.topappbar.LargeTopAppBar as CouiLargeTopAppBar
import com.itos.coui.topappbar.TopAppBarButton
import dev.cobackup.data.InstalledAppInfo
import dev.cobackup.data.KsuModuleInfo
import dev.cobackup.ui.MainViewModel
import dev.cobackup.ui.UiState
import dev.cobackup.ui.components.ActiveJobBanner
import dev.cobackup.ui.components.CoActionButton
import dev.cobackup.ui.components.CoCard
import dev.cobackup.ui.components.CoConfirmDialog
import dev.cobackup.ui.components.CoDivider
import dev.cobackup.ui.components.CoIconDisc
import dev.cobackup.ui.components.CoMenuRow
import dev.cobackup.ui.components.CoSectionTitle
import dev.cobackup.ui.components.CoSegmentedControl
import dev.cobackup.ui.components.CoStatusPill
import dev.cobackup.ui.components.CoSwitchRow
import dev.cobackup.ui.components.CoTextField
import dev.cobackup.ui.components.StatusTone
import dev.cobackup.ui.theme.LocalBlurEnabled
import dev.cobackup.ui.theme.MonoStyle
import dev.cobackup.ui.theme.compareDisplayNames
import dev.cobackup.ui.theme.formatBytes
import dev.cobackup.ui.theme.formatShortTime
import dev.cobackup.ui.theme.parseIsoEpochMillis

private enum class BackupCategory(val label: String) {
    APPS("应用"),
    MODULES("KSU 模块"),
    FILES("存储文件"),
}

private enum class AppFilter(val label: String) {
    USER("用户"),
    SYSTEM("系统"),
    BACKED_UP("已备份"),
    NOT_BACKED_UP("未备份"),
}

private enum class AppSort(val label: String) {
    NAME("名称"),
    BACKUP_TIME("备份时间"),
    SIZE("体积"),
    RECENT("更新"),
}

private val QuickStoragePresets = listOf(
    "相册 DCIM" to "/data/media/0/DCIM",
    "图片 Pictures" to "/data/media/0/Pictures",
    "下载 Download" to "/data/media/0/Download",
    "文档 Documents" to "/data/media/0/Documents",
    "音乐 Music" to "/data/media/0/Music",
    "影片 Movies" to "/data/media/0/Movies",
)

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AppsScreen(
    uiState: UiState,
    viewModel: MainViewModel,
) {
    val scheme = CouiTheme.colorScheme
    val blur = LocalBlurEnabled.current
    var category by remember { mutableStateOf(BackupCategory.APPS) }

    // App selection state
    var query by remember { mutableStateOf("") }
    var filter by remember { mutableStateOf(AppFilter.USER) }
    var sort by remember { mutableStateOf(AppSort.NAME) }
    var sortAscending by remember { mutableStateOf(true) }
    var selectedPkgs by remember { mutableStateOf(setOf<String>()) }
    var showBackupSheet by remember { mutableStateOf(false) }

    // KSU module selection state
    var selectedModIds by remember { mutableStateOf(setOf<String>()) }
    var showModBackupSheet by remember { mutableStateOf(false) }
    var showAdbBackupConfirm by remember { mutableStateOf(false) }

    // Storage file selection state
    var selectedPaths by remember { mutableStateOf(setOf<String>()) }
    var customPathInput by remember { mutableStateOf("") }
    var showFileBackupSheet by remember { mutableStateOf(false) }

    val latestBackupByPkg = remember(uiState.snapshots) {
        val map = HashMap<String, Pair<String, Long>>()
        for (s in uiState.snapshots) {
            if (s.kind == "app" && s.packageName.isNotBlank()) {
                val ms = parseIsoEpochMillis(s.time)
                val prev = map[s.packageName]
                if (prev == null || ms > prev.second) {
                    map[s.packageName] = s.time to ms
                }
            }
        }
        map
    }

    val latestBackupByMod = remember(uiState.snapshots) {
        val map = HashMap<String, Pair<String, Long>>()
        for (s in uiState.snapshots) {
            if (s.kind == "module" && s.moduleId.isNotBlank()) {
                val ms = parseIsoEpochMillis(s.time)
                val prev = map[s.moduleId]
                if (prev == null || ms > prev.second) {
                    map[s.moduleId] = s.time to ms
                }
            }
        }
        map
    }

    val filteredApps = remember(uiState.installedApps, query, filter, sort, sortAscending, latestBackupByPkg) {
        val q = query.trim().lowercase()
        val comparator = when (sort) {
            AppSort.NAME -> Comparator<InstalledAppInfo> { a, b ->
                val cmp = compareDisplayNames(a.label, b.label)
                if (sortAscending) cmp else -cmp
            }
            AppSort.BACKUP_TIME -> Comparator<InstalledAppInfo> { a, b ->
                val ma = latestBackupByPkg[a.packageName]?.second
                val mb = latestBackupByPkg[b.packageName]?.second
                when {
                    ma == null && mb == null -> compareDisplayNames(a.label, b.label)
                    ma == null -> 1 // keep never-backed-up apps at bottom
                    mb == null -> -1
                    else -> {
                        val cmp = ma.compareTo(mb)
                        if (cmp != 0) (if (sortAscending) cmp else -cmp) else compareDisplayNames(a.label, b.label)
                    }
                }
            }
            AppSort.SIZE -> Comparator<InstalledAppInfo> { a, b ->
                val cmp = a.apkSizeBytes.compareTo(b.apkSizeBytes)
                if (cmp != 0) (if (sortAscending) cmp else -cmp) else compareDisplayNames(a.label, b.label)
            }
            AppSort.RECENT -> Comparator<InstalledAppInfo> { a, b ->
                val cmp = a.lastUpdateTime.compareTo(b.lastUpdateTime)
                if (cmp != 0) (if (sortAscending) cmp else -cmp) else compareDisplayNames(a.label, b.label)
            }
        }
        uiState.installedApps
            .asSequence()
            .filter { app ->
                when (filter) {
                    AppFilter.USER -> !app.isSystem
                    AppFilter.SYSTEM -> app.isSystem
                    AppFilter.BACKED_UP -> latestBackupByPkg.containsKey(app.packageName)
                    AppFilter.NOT_BACKED_UP -> !app.isSystem && !latestBackupByPkg.containsKey(app.packageName)
                }
            }
            .filter { app ->
                q.isEmpty() || app.label.lowercase().contains(q) || app.packageName.lowercase().contains(q)
            }
            .sortedWith(comparator)
            .toList()
    }

    val hasFloatingBar = when (category) {
        BackupCategory.APPS -> selectedPkgs.isNotEmpty()
        BackupCategory.MODULES -> selectedModIds.isNotEmpty()
        BackupCategory.FILES -> selectedPaths.isNotEmpty()
    }

    CouiScaffold(
        modifier = Modifier.fillMaxSize(),
        containerColor = scheme.background,
        topBar = {
            CouiLargeTopAppBar(
                title = { Text("备份中心", fontWeight = FontWeight.Bold) },
                useCouiBlur = blur,
                actions = {
                    TopAppBarButton(
                        onClick = {
                            viewModel.loadApps()
                            viewModel.refreshAllData()
                        },
                    ) {
                        Icon(Icons.Rounded.Refresh, contentDescription = "刷新", modifier = Modifier.size(20.dp))
                    }
                },
            )
        },
    ) { innerPadding ->
        Box(modifier = Modifier.fillMaxSize()) {
            LazyColumn(
                modifier = Modifier.fillMaxSize(),
                contentPadding = PaddingValues(
                    top = innerPadding.calculateTopPadding() + 8.dp,
                    bottom = innerPadding.calculateBottomPadding() + if (hasFloatingBar) 176.dp else 108.dp,
                    start = 16.dp,
                    end = 16.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (!uiState.connected) {
                    item(key = "daemon_warn") {
                        CoCard(modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(16.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                CoIconDisc(icon = Icons.Rounded.WarningAmber, tint = Color(0xFFD97706))
                                Spacer(Modifier.width(12.dp))
                                Column(modifier = Modifier.weight(1f)) {
                                    Text("Root 守护进程未连接", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                    Text(
                                        uiState.connectionError ?: "点击拉起 KernelSU 守护进程",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = scheme.onSurfaceVariant,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                Spacer(Modifier.width(8.dp))
                                CoActionButton(
                                    text = "连接",
                                    onClick = { viewModel.connectToDaemon(tryStartService = true) },
                                    primary = true,
                                    minHeight = 36.dp,
                                )
                            }
                        }
                    }
                }

                item(key = "active_job") {
                    ActiveJobBanner(
                        job = uiState.activeJob,
                        onCancel = { viewModel.cancelActiveJob() },
                        onDismiss = { viewModel.dismissCompletedJobBanner() },
                    )
                }

                // 3-mode category switcher: Apps | KSU Modules | Storage Files
                item(key = "category_switch") {
                    CoSegmentedControl(
                        items = BackupCategory.entries,
                        selected = category,
                        onSelect = {
                            category = it
                            if (it == BackupCategory.MODULES && uiState.ksuModules.isEmpty()) {
                                viewModel.loadModules()
                            } else if (it == BackupCategory.FILES && uiState.storageEntries.isEmpty()) {
                                viewModel.browseStorage(uiState.browsePath)
                            }
                        },
                        label = { it.label },
                    )
                }

                when (category) {
                    BackupCategory.APPS -> {
                        item(key = "app_controls") {
                            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                CoTextField(
                                    value = query,
                                    onValueChange = { query = it },
                                    label = "搜索应用名或包名 · ${filteredApps.size} 个",
                                )
                                CoSegmentedControl(
                                    items = AppFilter.entries,
                                    selected = filter,
                                    onSelect = { filter = it },
                                    label = { it.label },
                                )
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CoSegmentedControl(
                                        items = AppSort.entries,
                                        selected = sort,
                                        onSelect = { next ->
                                            if (next == sort) {
                                                sortAscending = !sortAscending
                                            } else {
                                                sort = next
                                                sortAscending = (next == AppSort.NAME)
                                            }
                                        },
                                        label = { it.label },
                                        modifier = Modifier.weight(1f),
                                    )
                                    CoActionButton(
                                        text = if (sortAscending) "正序" else "倒序",
                                        leadingIcon = if (sortAscending) Icons.Rounded.ArrowUpward else Icons.Rounded.ArrowDownward,
                                        onClick = { sortAscending = !sortAscending },
                                        minHeight = 38.dp,
                                    )
                                }
                            }
                        }

                        if (uiState.loadingApps) {
                            item(key = "apps_loading") {
                                Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                                    CircularProgressIndicator(color = scheme.controlAccent)
                                }
                            }
                        } else {
                            items(items = filteredApps, key = { it.packageName }) { app ->
                                val isSelected = selectedPkgs.contains(app.packageName)
                                AppItemCard(
                                    app = app,
                                    selected = isSelected,
                                    lastBackupIso = latestBackupByPkg[app.packageName]?.first,
                                    viewModel = viewModel,
                                    onToggle = {
                                        selectedPkgs = if (isSelected) selectedPkgs - app.packageName else selectedPkgs + app.packageName
                                    },
                                )
                            }
                        }
                    }

                    BackupCategory.MODULES -> {
                        item(key = "adb_env_card") {
                            CoCard(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    CoIconDisc(icon = Icons.Rounded.Security, tint = scheme.controlAccent, size = 40.dp, iconSize = 20.dp)
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text("完整 Root 环境 (/data/adb)", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                        Text(
                                            "一键备份全部模块及 agh/box/lspd 等外置数据与 service.d 脚本，保留逐文件 SELinux 标签，还原前自动生成回滚包。",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = scheme.onSurfaceVariant,
                                        )
                                    }
                                    CoActionButton(
                                        text = "整备",
                                        onClick = { showAdbBackupConfirm = true },
                                        enabled = uiState.repos.isNotEmpty() && uiState.connected,
                                        primary = true,
                                        minHeight = 36.dp,
                                    )
                                }
                            }
                        }

                        item(key = "mod_header") {
                            CoSectionTitle(
                                title = "已安装的 KernelSU / Magisk 模块 (${uiState.ksuModules.size})",
                                trailing = {
                                    CoActionButton(
                                        text = if (selectedModIds.size == uiState.ksuModules.size && uiState.ksuModules.isNotEmpty()) "清空" else "全选",
                                        onClick = {
                                            selectedModIds = if (selectedModIds.size == uiState.ksuModules.size) {
                                                emptySet()
                                            } else {
                                                uiState.ksuModules.map { it.id }.toSet()
                                            }
                                        },
                                        minHeight = 32.dp,
                                    )
                                },
                            )
                        }

                        if (uiState.loadingModules) {
                            item(key = "mods_loading") {
                                Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                                    CircularProgressIndicator(color = scheme.controlAccent)
                                }
                            }
                        } else if (uiState.ksuModules.isEmpty()) {
                            item(key = "mods_empty") {
                                CoCard(modifier = Modifier.fillMaxWidth()) {
                                    Column(modifier = Modifier.padding(18.dp)) {
                                        Text("未扫描到 KernelSU 模块", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                        Text(
                                            "请确认已连接 Root 守护进程，且 /data/adb/modules 目录下存在已安装模块。",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = scheme.onSurfaceVariant,
                                        )
                                    }
                                }
                            }
                        } else {
                            items(items = uiState.ksuModules, key = { it.id }) { mod ->
                                val isSelected = selectedModIds.contains(mod.id)
                                ModuleItemCard(
                                    mod = mod,
                                    selected = isSelected,
                                    lastBackupIso = latestBackupByMod[mod.id]?.first,
                                    onToggle = {
                                        selectedModIds = if (isSelected) selectedModIds - mod.id else selectedModIds + mod.id
                                    },
                                )
                            }
                        }
                    }

                    BackupCategory.FILES -> {
                        // Quick Presets
                        item(key = "file_presets") {
                            CoCard(modifier = Modifier.fillMaxWidth()) {
                                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                    Text("常用存储目录快捷勾选", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                    FlowRow(
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        verticalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        QuickStoragePresets.forEach { (label, path) ->
                                            val picked = selectedPaths.contains(path)
                                            CoActionButton(
                                                text = if (picked) "✓ $label" else label,
                                                onClick = {
                                                    selectedPaths = if (picked) selectedPaths - path else selectedPaths + path
                                                },
                                                primary = picked,
                                                minHeight = 34.dp,
                                            )
                                        }
                                    }
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        CoTextField(
                                            value = customPathInput,
                                            onValueChange = { customPathInput = it },
                                            label = "手动输入任意路径（如 /sdcard/Work 或 /data/adb/...）",
                                            modifier = Modifier.weight(1f),
                                        )
                                        CoActionButton(
                                            text = "添加",
                                            leadingIcon = Icons.Rounded.Add,
                                            onClick = {
                                                val p = customPathInput.trim()
                                                if (p.isNotEmpty()) {
                                                    selectedPaths = selectedPaths + p
                                                    customPathInput = ""
                                                }
                                            },
                                            primary = true,
                                            minHeight = 46.dp,
                                        )
                                    }
                                }
                            }
                        }

                        // Saved File Backup Targets
                        if (uiState.fileTargets.isNotEmpty()) {
                            item(key = "saved_targets_title") {
                                CoSectionTitle("已保存的文件备份方案 (${uiState.fileTargets.size})")
                            }
                            items(items = uiState.fileTargets, key = { it.id }) { ft ->
                                CoCard(modifier = Modifier.fillMaxWidth()) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth().padding(14.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(ft.name, style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                            Text(
                                                ft.paths.joinToString(", "),
                                                style = MonoStyle,
                                                color = scheme.onSurfaceVariant,
                                                maxLines = 2,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                        Spacer(Modifier.width(8.dp))
                                        CoActionButton(
                                            text = "备份",
                                            onClick = {
                                                val repoId = uiState.selectedRepoId.ifBlank { uiState.repos.firstOrNull()?.id.orEmpty() }
                                                if (repoId.isNotBlank()) {
                                                    viewModel.startFileBackup(repoId, ft.name, ft.paths, ft.excludes)
                                                }
                                            },
                                            primary = true,
                                            minHeight = 34.dp,
                                        )
                                        Spacer(Modifier.width(6.dp))
                                        CoActionButton(
                                            text = "",
                                            leadingIcon = Icons.Rounded.Delete,
                                            onClick = { viewModel.deleteFileTarget(ft.id) },
                                            destructive = true,
                                            minHeight = 34.dp,
                                        )
                                    }
                                }
                            }
                        }

                        // Directory Browser
                        item(key = "browser_header") {
                            CoCard(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text("存储目录浏览器", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                                        Text(uiState.browsePath, style = MonoStyle, color = scheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                    if (uiState.browsePath != "/" && uiState.browsePath != "/data/media/0") {
                                        CoActionButton(
                                            text = "上级",
                                            leadingIcon = Icons.Rounded.ArrowUpward,
                                            onClick = {
                                                val parent = uiState.browsePath.substringBeforeLast('/', "/data/media/0").ifBlank { "/" }
                                                viewModel.browseStorage(parent)
                                            },
                                            minHeight = 34.dp,
                                        )
                                    }
                                }
                            }
                        }

                        if (uiState.loadingStorage) {
                            item(key = "storage_loading") {
                                Box(Modifier.fillMaxWidth().padding(32.dp), contentAlignment = Alignment.Center) {
                                    CircularProgressIndicator(color = scheme.controlAccent)
                                }
                            }
                        } else {
                            items(items = uiState.storageEntries, key = { it.path }) { entry ->
                                val isSelected = selectedPaths.contains(entry.path)
                                CoCard(
                                    modifier = Modifier.fillMaxWidth(),
                                    onClick = {
                                        if (entry.isDir) {
                                            viewModel.browseStorage(entry.path)
                                        } else {
                                            selectedPaths = if (isSelected) selectedPaths - entry.path else selectedPaths + entry.path
                                        }
                                    },
                                ) {
                                    Row(
                                        modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 11.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        CoIconDisc(
                                            icon = if (entry.isDir) Icons.Rounded.Folder else Icons.Rounded.InsertDriveFile,
                                            tint = if (entry.isDir) Color(0xFFD97706) else scheme.controlAccent,
                                            size = 36.dp,
                                            iconSize = 18.dp,
                                        )
                                        Spacer(Modifier.width(12.dp))
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(entry.name, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = scheme.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            Text(
                                                if (entry.isDir) "点击进入目录 · 右侧勾选备份" else formatBytes(entry.sizeBytes),
                                                style = MaterialTheme.typography.labelSmall,
                                                color = scheme.onSurfaceVariant,
                                            )
                                        }
                                        Checkbox(
                                            checked = isSelected,
                                            onCheckedChange = {
                                                selectedPaths = if (isSelected) selectedPaths - entry.path else selectedPaths + entry.path
                                            },
                                            colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Floating batch action bar
            AnimatedVisibility(
                visible = hasFloatingBar,
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(bottom = innerPadding.calculateBottomPadding() + 94.dp, start = 16.dp, end = 16.dp),
            ) {
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        when (category) {
                            BackupCategory.APPS -> {
                                CoActionButton(
                                    text = if (selectedPkgs.size == filteredApps.size) "清空" else "全选",
                                    onClick = {
                                        selectedPkgs = if (selectedPkgs.size == filteredApps.size) emptySet() else filteredApps.map { it.packageName }.toSet()
                                    },
                                    minHeight = 38.dp,
                                )
                                CoActionButton(
                                    text = "反选",
                                    onClick = { selectedPkgs = filteredApps.map { it.packageName }.toSet() - selectedPkgs },
                                    minHeight = 38.dp,
                                )
                                Spacer(Modifier.weight(1f))
                                CoActionButton(
                                    text = "备份应用 (${selectedPkgs.size})",
                                    leadingIcon = Icons.Rounded.CloudUpload,
                                    onClick = { showBackupSheet = true },
                                    primary = true,
                                    minHeight = 40.dp,
                                )
                            }
                            BackupCategory.MODULES -> {
                                CoActionButton(
                                    text = "清空",
                                    onClick = { selectedModIds = emptySet() },
                                    minHeight = 38.dp,
                                )
                                Spacer(Modifier.weight(1f))
                                CoActionButton(
                                    text = "备份模块 (${selectedModIds.size})",
                                    leadingIcon = Icons.Rounded.CloudUpload,
                                    onClick = { showModBackupSheet = true },
                                    primary = true,
                                    minHeight = 40.dp,
                                )
                            }
                            BackupCategory.FILES -> {
                                CoActionButton(
                                    text = "清空",
                                    onClick = { selectedPaths = emptySet() },
                                    minHeight = 38.dp,
                                )
                                Spacer(Modifier.weight(1f))
                                CoActionButton(
                                    text = "备份路径 (${selectedPaths.size})",
                                    leadingIcon = Icons.Rounded.CloudUpload,
                                    onClick = { showFileBackupSheet = true },
                                    primary = true,
                                    minHeight = 40.dp,
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (showBackupSheet) {
        BackupOptionsSheet(
            selectedCount = selectedPkgs.size,
            uiState = uiState,
            onDismiss = { showBackupSheet = false },
            onConfirm = { repoId, includeApk, includeExternal, excludeCache ->
                val targetApps = uiState.installedApps.filter { selectedPkgs.contains(it.packageName) }
                viewModel.startBackup(repoId, targetApps, includeApk, includeExternal, excludeCache)
                showBackupSheet = false
                selectedPkgs = emptySet()
            },
        )
    }

    if (showModBackupSheet) {
        ModuleBackupSheet(
            selectedCount = selectedModIds.size,
            uiState = uiState,
            onDismiss = { showModBackupSheet = false },
            onConfirm = { repoId ->
                viewModel.startModuleBackup(repoId, selectedModIds.toList())
                showModBackupSheet = false
                selectedModIds = emptySet()
            },
        )
    }

    if (showAdbBackupConfirm) {
        val targetRepo = uiState.repos.firstOrNull { it.id == uiState.selectedRepoId } ?: uiState.repos.firstOrNull()
        if (targetRepo != null) {
            CoConfirmDialog(
                title = "整备 Root 环境 (/data/adb)",
                message = "将把 /data/adb 下的全部模块、外置数据目录及 service.d 脚本备份到仓库「${targetRepo.name}」（自动排除 COBackup 临时缓存与日志）。确定开始？",
                confirmText = "开始备份",
                onConfirm = {
                    viewModel.startAdbEnvBackup(targetRepo.id)
                    showAdbBackupConfirm = false
                },
                onDismiss = { showAdbBackupConfirm = false },
            )
        } else {
            showAdbBackupConfirm = false
        }
    }

    if (showFileBackupSheet) {
        FileBackupSheet(
            selectedPaths = selectedPaths.toList(),
            uiState = uiState,
            onDismiss = { showFileBackupSheet = false },
            onBackupNow = { repoId, name, excludes ->
                viewModel.startFileBackup(repoId, name, selectedPaths.toList(), excludes)
                showFileBackupSheet = false
                selectedPaths = emptySet()
            },
            onSaveTarget = { name, excludes ->
                viewModel.saveFileTarget(name, selectedPaths.toList(), excludes)
            },
        )
    }
}

@Composable
private fun ModuleItemCard(
    mod: KsuModuleInfo,
    selected: Boolean,
    lastBackupIso: String?,
    onToggle: () -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    CoCard(modifier = Modifier.fillMaxWidth(), onClick = onToggle) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            CoIconDisc(
                icon = Icons.Rounded.Extension,
                tint = if (mod.enabled) scheme.controlAccent else scheme.onSurfaceVariant,
                size = 42.dp,
                iconSize = 21.dp,
            )
            Spacer(Modifier.width(12.dp))
            Column(modifier = Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = mod.name,
                        style = MaterialTheme.typography.bodyLarge,
                        fontWeight = FontWeight.Medium,
                        color = scheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    CoStatusPill(
                        text = if (mod.enabled) "已启用" else "已禁用",
                        tone = if (mod.enabled) StatusTone.Emerald else StatusTone.Neutral,
                    )
                }
                Text(
                    text = "${mod.id} · ${mod.version.ifBlank { "?" }} · ${formatBytes(mod.sizeBytes)}",
                    style = MonoStyle,
                    color = scheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (mod.description.isNotBlank()) {
                    Text(
                        text = mod.description,
                        style = MaterialTheme.typography.bodySmall,
                        color = scheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (lastBackupIso != null) {
                    Text(
                        text = "上次备份: ${formatShortTime(lastBackupIso)}",
                        style = MaterialTheme.typography.labelSmall,
                        color = scheme.controlAccent,
                    )
                }
            }
            Checkbox(
                checked = selected,
                onCheckedChange = { onToggle() },
                colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
            )
        }
    }
}

@Composable
private fun AppItemCard(
    app: InstalledAppInfo,
    selected: Boolean,
    lastBackupIso: String?,
    viewModel: MainViewModel,
    onToggle: () -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    var icon by remember(app.packageName) { mutableStateOf(viewModel.getCachedIcon(app.packageName)) }
    LaunchedEffect(app.packageName) {
        if (icon == null) icon = viewModel.loadAppIcon(app.packageName)
    }

    CoCard(modifier = Modifier.fillMaxWidth(), onClick = onToggle) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(
                modifier = Modifier
                    .size(44.dp)
                    .clip(CouiShape(12.dp, 2.5f))
                    .background(scheme.controlAccent.copy(alpha = 0.10f)),
                contentAlignment = Alignment.Center,
            ) {
                val bmp = icon
                if (bmp != null) {
                    Image(bitmap = bmp, contentDescription = app.label, modifier = Modifier.fillMaxSize())
                } else {
                    Icon(Icons.Rounded.Apps, contentDescription = null, tint = scheme.controlAccent)
                }
            }
            Spacer(Modifier.width(12.dp))
            Column(modifier = Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = app.label,
                        style = MaterialTheme.typography.bodyLarge,
                        fontWeight = FontWeight.Medium,
                        color = scheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                    if (lastBackupIso != null) {
                        CoStatusPill(text = "已备份", tone = StatusTone.Emerald)
                    }
                }
                Text(
                    text = "${app.packageName} · v${app.versionName.ifBlank { "?" }} · ${formatBytes(app.apkSizeBytes)}",
                    style = MaterialTheme.typography.bodySmall,
                    color = scheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (lastBackupIso != null) {
                    Text(
                        text = "上次备份: ${formatShortTime(lastBackupIso)}",
                        style = MaterialTheme.typography.labelSmall,
                        color = scheme.onSurfaceVariant,
                    )
                }
            }
            Spacer(Modifier.width(6.dp))
            Checkbox(
                checked = selected,
                onCheckedChange = { onToggle() },
                colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun BackupOptionsSheet(
    selectedCount: Int,
    uiState: UiState,
    onDismiss: () -> Unit,
    onConfirm: (repoId: String, includeApk: Boolean, includeExternal: Boolean, excludeCache: Boolean) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var repoIdx by remember(uiState.repos, uiState.selectedRepoId) {
        mutableIntStateOf(uiState.repos.indexOfFirst { it.id == uiState.selectedRepoId }.coerceAtLeast(0))
    }
    var includeApk by remember { mutableStateOf(true) }
    var includeExternal by remember { mutableStateOf(false) }
    var excludeCache by remember(uiState.config.excludeCache) { mutableStateOf(uiState.config.excludeCache) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("立即备份应用（$selectedCount 个）", style = MaterialTheme.typography.titleLarge, color = scheme.onSurface)
            if (uiState.repos.isEmpty()) {
                Text("请先前往「设置」页添加一个备份仓库。", style = MaterialTheme.typography.bodyMedium, color = scheme.onSurfaceVariant)
            } else {
                val repoLabels = uiState.repos.map { "${it.name} (${it.type.uppercase()})" }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    CoMenuRow(
                        title = "目标仓库",
                        options = repoLabels,
                        selected = repoLabels.getOrElse(repoIdx) { repoLabels.first() },
                        onSelect = { repoIdx = repoLabels.indexOf(it).coerceAtLeast(0) },
                        icon = Icons.Rounded.Backup,
                    )
                    CoDivider()
                    CoSwitchRow(title = "包含安装包 (APK / Split APKs)", checked = includeApk, onCheckedChange = { includeApk = it })
                    CoDivider()
                    CoSwitchRow(title = "包含外部存储 (Android/data, obb, media)", checked = includeExternal, onCheckedChange = { includeExternal = it })
                    CoDivider()
                    CoSwitchRow(title = "排除缓存目录 (cache / code_cache)", checked = excludeCache, onCheckedChange = { excludeCache = it })
                }
                CoActionButton(
                    text = "开始增量快照备份",
                    leadingIcon = Icons.Rounded.CloudUpload,
                    onClick = {
                        val repo = uiState.repos.getOrNull(repoIdx) ?: return@CoActionButton
                        onConfirm(repo.id, includeApk, includeExternal, excludeCache)
                    },
                    primary = true,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ModuleBackupSheet(
    selectedCount: Int,
    uiState: UiState,
    onDismiss: () -> Unit,
    onConfirm: (repoId: String) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var repoIdx by remember(uiState.repos, uiState.selectedRepoId) {
        mutableIntStateOf(uiState.repos.indexOfFirst { it.id == uiState.selectedRepoId }.coerceAtLeast(0))
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text("备份 KernelSU 模块（$selectedCount 个）", style = MaterialTheme.typography.titleLarge, color = scheme.onSurface)
            Text(
                "将完整备份所选 /data/adb/modules/<id> 目录与元数据，支持换机或重刷系统后一键恢复。",
                style = MaterialTheme.typography.bodySmall,
                color = scheme.onSurfaceVariant,
            )
            if (uiState.repos.isEmpty()) {
                Text("请先在「设置」页添加一个备份仓库。", style = MaterialTheme.typography.bodyMedium, color = scheme.onSurfaceVariant)
            } else {
                val repoLabels = uiState.repos.map { "${it.name} (${it.type.uppercase()})" }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    CoMenuRow(
                        title = "目标仓库",
                        options = repoLabels,
                        selected = repoLabels.getOrElse(repoIdx) { repoLabels.first() },
                        onSelect = { repoIdx = repoLabels.indexOf(it).coerceAtLeast(0) },
                        icon = Icons.Rounded.Backup,
                    )
                }
                CoActionButton(
                    text = "开始备份模块",
                    leadingIcon = Icons.Rounded.CloudUpload,
                    onClick = {
                        val repo = uiState.repos.getOrNull(repoIdx) ?: return@CoActionButton
                        onConfirm(repo.id)
                    },
                    primary = true,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun FileBackupSheet(
    selectedPaths: List<String>,
    uiState: UiState,
    onDismiss: () -> Unit,
    onBackupNow: (repoId: String, name: String, excludes: List<String>) -> Unit,
    onSaveTarget: (name: String, excludes: List<String>) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var repoIdx by remember(uiState.repos, uiState.selectedRepoId) {
        mutableIntStateOf(uiState.repos.indexOfFirst { it.id == uiState.selectedRepoId }.coerceAtLeast(0))
    }
    var name by remember(selectedPaths) {
        val defaultName = if (selectedPaths.size == 1) selectedPaths.first().substringAfterLast('/') else "存储文件备份 (${selectedPaths.size} 项)"
        mutableStateOf(defaultName)
    }
    var excludesText by remember { mutableStateOf(".thumbnails,*.tmp") }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text("备份存储文件（${selectedPaths.size} 条路径）", style = MaterialTheme.typography.titleLarge, color = scheme.onSurface)
            Text(selectedPaths.joinToString("\n"), style = MonoStyle, color = scheme.onSurfaceVariant, maxLines = 4, overflow = TextOverflow.Ellipsis)
            CoTextField(value = name, onValueChange = { name = it }, label = "备份名称")
            CoTextField(value = excludesText, onValueChange = { excludesText = it }, label = "排除规则（逗号分隔，选填）")
            if (uiState.repos.isEmpty()) {
                Text("请先在「设置」页添加一个备份仓库。", style = MaterialTheme.typography.bodyMedium, color = scheme.onSurfaceVariant)
            } else {
                val repoLabels = uiState.repos.map { "${it.name} (${it.type.uppercase()})" }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    CoMenuRow(
                        title = "目标仓库",
                        options = repoLabels,
                        selected = repoLabels.getOrElse(repoIdx) { repoLabels.first() },
                        onSelect = { repoIdx = repoLabels.indexOf(it).coerceAtLeast(0) },
                        icon = Icons.Rounded.Backup,
                    )
                }
                val excl = excludesText.split(",").map { it.trim() }.filter { it.isNotEmpty() }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    CoActionButton(
                        text = "存为常用方案",
                        leadingIcon = Icons.Rounded.BookmarkAdd,
                        onClick = { onSaveTarget(name.ifBlank { "存储文件备份" }, excl) },
                        modifier = Modifier.weight(1f),
                    )
                    CoActionButton(
                        text = "立即增量备份",
                        leadingIcon = Icons.Rounded.CloudUpload,
                        onClick = {
                            val repo = uiState.repos.getOrNull(repoIdx) ?: return@CoActionButton
                            onBackupNow(repo.id, name.ifBlank { "存储文件备份" }, excl)
                        },
                        primary = true,
                        modifier = Modifier.weight(1f),
                    )
                }
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}
