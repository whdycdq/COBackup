package dev.cobackup.ui.snapshots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.material.icons.rounded.ArrowDownward
import androidx.compose.material.icons.rounded.ArrowUpward
import androidx.compose.material.icons.rounded.CleaningServices
import androidx.compose.material.icons.rounded.CloudDownload
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.Restore
import androidx.compose.material.icons.rounded.Storage
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.itos.coui.layout.Scaffold as CouiScaffold
import com.itos.coui.shape.CouiCapsuleShape
import com.itos.coui.shape.CouiShape
import com.itos.coui.theme.CouiTheme
import com.itos.coui.topappbar.LargeTopAppBar as CouiLargeTopAppBar
import com.itos.coui.topappbar.TopAppBarButton
import dev.cobackup.data.FileRestoreRequest
import dev.cobackup.data.ModuleRestoreItem
import dev.cobackup.data.RepoStats
import dev.cobackup.data.RestoreItem
import dev.cobackup.data.SnapshotInfo
import dev.cobackup.ui.MainViewModel
import dev.cobackup.ui.UiState
import dev.cobackup.ui.components.ActiveJobBanner
import dev.cobackup.ui.components.CoActionButton
import dev.cobackup.ui.components.CoCard
import dev.cobackup.ui.components.CoConfirmDialog
import dev.cobackup.ui.components.CoDivider
import dev.cobackup.ui.components.CoIconDisc
import dev.cobackup.ui.components.CoMenuRow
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

private enum class SnapshotFilter(val label: String, val kind: String?) {
    ALL("全部", null),
    APPS("应用", "app"),
    MODULES("KSU 模块", "module"),
    FILES("存储文件", "files"),
}

private enum class SnapshotInstallFilter(val label: String) {
    ALL("全部状态"),
    NOT_INSTALLED("未安装"),
    INSTALLED("已安装"),
}

private enum class SnapshotSortField(val label: String) {
    TIME("备份时间"),
    NAME("名称"),
}

private data class SnapshotGroup(
    val groupKey: String,
    val kind: String,
    val displayLabel: String,
    val subtitle: String,
    val isInstalled: Boolean?, // null when not applicable (files) or still loading
    val latestEpochMs: Long,
    val snapshots: List<SnapshotInfo>,
)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SnapshotsScreen(
    uiState: UiState,
    viewModel: MainViewModel,
) {
    val scheme = CouiTheme.colorScheme
    val blur = LocalBlurEnabled.current
    val selfPackageName = LocalContext.current.packageName
    var query by remember { mutableStateOf("") }
    var snapFilter by remember { mutableStateOf(SnapshotFilter.ALL) }
    var installFilter by remember { mutableStateOf(SnapshotInstallFilter.ALL) }
    var sortField by remember { mutableStateOf(SnapshotSortField.TIME) }
    var sortAscending by remember { mutableStateOf(false) }
    var expandedKey by remember { mutableStateOf<String?>(null) }
    var selectedSnap by remember { mutableStateOf<SnapshotInfo?>(null) }
    var pendingDeleteSnap by remember { mutableStateOf<SnapshotInfo?>(null) }

    // Multi-select map: groupKey -> chosen SnapshotInfo (always defaults to latest snapshot!)
    var selectedByGroup by remember(uiState.selectedRepoId) { mutableStateOf(mapOf<String, SnapshotInfo>()) }
    var showBatchRestoreSheet by remember { mutableStateOf(false) }
    var showBatchDeleteConfirm by remember { mutableStateOf(false) }

    val appLabelByPkg = remember(uiState.installedApps) {
        uiState.installedApps.associate { it.packageName to it.label }
    }
    val installedPkgSet = remember(uiState.installedApps, selfPackageName) {
        uiState.installedApps.mapTo(HashSet(uiState.installedApps.size + 1)) { it.packageName }.apply {
            add(selfPackageName)
        }
    }
    val installedModIds = remember(uiState.ksuModules) {
        uiState.ksuModules.map { it.id }.toSet()
    }
    val appsLoaded = !uiState.loadingApps
    val modsLoaded = uiState.connected && !uiState.loadingModules

    val baseGroups = remember(
        uiState.snapshots,
        snapFilter,
        appLabelByPkg,
        installedPkgSet,
        installedModIds,
        appsLoaded,
        modsLoaded,
    ) {
        uiState.snapshots
            .filter {
                snapFilter.kind == null ||
                    it.kind == snapFilter.kind ||
                    (snapFilter == SnapshotFilter.MODULES && it.kind == "adb")
            }
            .groupBy { s ->
                when (s.kind) {
                    "adb" -> "adb:root"
                    "module" -> "mod:${s.moduleId.ifBlank { s.shortId }}"
                    "files" -> "files:${s.fileSetId.ifBlank { s.appLabel.ifBlank { s.shortId } }}"
                    else -> "app:${s.packageName.ifBlank { s.shortId }}"
                }
            }
            .map { (key, rawSnaps) ->
                val snaps = rawSnaps.sortedByDescending { parseIsoEpochMillis(it.time) }
                val first = snaps.first()
                val latestMs = parseIsoEpochMillis(first.time)
                when (first.kind) {
                    "adb" -> SnapshotGroup(
                        groupKey = key,
                        kind = "adb",
                        displayLabel = first.appLabel.ifBlank { "Root 环境 (/data/adb)" },
                        subtitle = "完整 /data/adb 模块与外置数据",
                        isInstalled = null,
                        latestEpochMs = latestMs,
                        snapshots = snaps,
                    )
                    "module" -> SnapshotGroup(
                        groupKey = key,
                        kind = "module",
                        displayLabel = first.appLabel.ifBlank { first.moduleId },
                        subtitle = "KSU 模块 · ${first.moduleId}",
                        isInstalled = if (modsLoaded && first.moduleId.isNotBlank()) installedModIds.contains(first.moduleId) else null,
                        latestEpochMs = latestMs,
                        snapshots = snaps,
                    )
                    "files" -> SnapshotGroup(
                        groupKey = key,
                        kind = "files",
                        displayLabel = first.appLabel.ifBlank { first.fileSetId.ifBlank { "存储文件" } },
                        subtitle = "存储文件 · ${first.paths.firstOrNull().orEmpty()}",
                        isInstalled = null,
                        latestEpochMs = latestMs,
                        snapshots = snaps,
                    )
                    else -> SnapshotGroup(
                        groupKey = key,
                        kind = "app",
                        displayLabel = appLabelByPkg[first.packageName]
                            ?: snaps.firstOrNull { it.appLabel.isNotBlank() }?.appLabel
                            ?: first.packageName,
                        subtitle = first.packageName,
                        isInstalled = if (appsLoaded && first.packageName.isNotBlank()) installedPkgSet.contains(first.packageName) else null,
                        latestEpochMs = latestMs,
                        snapshots = snaps,
                    )
                }
            }
    }

    val notInstalledCount = remember(baseGroups) {
        baseGroups.count { it.isInstalled == false }
    }

    val groups = remember(baseGroups, snapFilter, installFilter, query, sortField, sortAscending) {
        val q = query.trim().lowercase()
        val effectiveInstallFilter = if (snapFilter == SnapshotFilter.FILES) SnapshotInstallFilter.ALL else installFilter
        val filtered = baseGroups
            .filter { g ->
                when (effectiveInstallFilter) {
                    SnapshotInstallFilter.ALL -> true
                    SnapshotInstallFilter.NOT_INSTALLED -> g.isInstalled == false
                    SnapshotInstallFilter.INSTALLED -> g.isInstalled == true
                }
            }
            .filter { g ->
                q.isEmpty() || g.displayLabel.lowercase().contains(q) || g.subtitle.lowercase().contains(q)
            }
        val comparator = when (sortField) {
            SnapshotSortField.TIME -> Comparator<SnapshotGroup> { a, b ->
                val cmp = a.latestEpochMs.compareTo(b.latestEpochMs)
                if (cmp != 0) {
                    if (sortAscending) cmp else -cmp
                } else {
                    compareDisplayNames(a.displayLabel, b.displayLabel)
                }
            }
            SnapshotSortField.NAME -> Comparator<SnapshotGroup> { a, b ->
                val cmp = compareDisplayNames(a.displayLabel, b.displayLabel)
                if (cmp != 0) {
                    if (sortAscending) cmp else -cmp
                } else {
                    b.latestEpochMs.compareTo(a.latestEpochMs)
                }
            }
        }
        filtered.sortedWith(comparator)
    }

    // Prune any stale selections if snapshots reloaded/deleted
    val activeSelections = remember(selectedByGroup, uiState.snapshots) {
        val validIds = uiState.snapshots.map { it.id }.toSet()
        selectedByGroup.filterValues { validIds.contains(it.id) }
    }

    // Map of base snapshot full ID -> dependent 4 KiB page-delta snapshots referencing it via dbbase:<id>
    val protectedBaseDependents = remember(uiState.snapshots) {
        val byId = HashMap<String, SnapshotInfo>(uiState.snapshots.size * 2)
        for (s in uiState.snapshots) {
            if (s.id.isNotBlank()) byId[s.id] = s
            if (s.shortId.isNotBlank()) byId[s.shortId] = s
        }
        val map = LinkedHashMap<String, MutableList<SnapshotInfo>>()
        for (s in uiState.snapshots) {
            for (tag in s.tags) {
                if (!tag.startsWith("dbbase:")) continue
                val ref = tag.removePrefix("dbbase:").trim()
                if (ref.isEmpty()) continue
                val target = byId[ref]
                    ?: uiState.snapshots.firstOrNull {
                        it.id.startsWith(ref) || it.shortId.startsWith(ref) || ref.startsWith(it.shortId)
                    }
                    ?: continue
                if (target.id == s.id) continue
                map.getOrPut(target.id) { mutableListOf() }.add(s)
            }
        }
        map.mapValues { it.value.toList() }
    }

    val currentStats = uiState.repoStats[uiState.selectedRepoId]
    val loadingStats = uiState.loadingStatsRepoId == uiState.selectedRepoId
    val visibleSelectedCount = remember(groups, activeSelections) {
        groups.count { activeSelections.containsKey(it.groupKey) }
    }
    val allVisibleSelected = groups.isNotEmpty() && visibleSelectedCount == groups.size

    CouiScaffold(
        modifier = Modifier.fillMaxSize(),
        containerColor = scheme.background,
        topBar = {
            CouiLargeTopAppBar(
                title = { Text("快照", fontWeight = FontWeight.Bold) },
                useCouiBlur = blur,
                actions = {
                    TopAppBarButton(onClick = {
                        viewModel.loadApps()
                        viewModel.loadModules()
                        viewModel.loadSnapshots()
                        if (uiState.selectedRepoId.isNotBlank()) {
                            viewModel.loadRepoStats(uiState.selectedRepoId, silent = true)
                        }
                    }) {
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
                    bottom = innerPadding.calculateBottomPadding() + if (activeSelections.isNotEmpty()) 176.dp else 108.dp,
                    start = 16.dp,
                    end = 16.dp,
                ),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                item(key = "active_job") {
                    ActiveJobBanner(
                        job = uiState.activeJob,
                        onCancel = { viewModel.cancelActiveJob() },
                        onDismiss = { viewModel.dismissCompletedJobBanner() },
                    )
                }

                if (uiState.repos.isNotEmpty()) {
                    item(key = "repo_and_space") {
                        val repoNames = uiState.repos.map { it.name }
                        val currentRepo = uiState.repos.firstOrNull { it.id == uiState.selectedRepoId } ?: uiState.repos.first()
                        CoCard(modifier = Modifier.fillMaxWidth()) {
                            CoMenuRow(
                                title = "当前仓库 (${currentRepo.type.uppercase()})",
                                subtitle = "${groups.size} 项分组 · ${uiState.snapshots.size} 份快照",
                                options = repoNames,
                                selected = currentRepo.name,
                                onSelect = { pickedName ->
                                    uiState.repos.firstOrNull { it.name == pickedName }?.let { viewModel.selectRepo(it.id) }
                                },
                                icon = Icons.Rounded.Storage,
                            )
                            CoDivider()
                            RepoSpaceMonitorBlock(
                                stats = currentStats,
                                loading = loadingStats,
                                onRefresh = { viewModel.loadRepoStats(currentRepo.id) },
                                onPrune = { viewModel.pruneRepo(currentRepo.id) },
                            )
                        }
                    }
                }

                item(key = "filters") {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        CoSegmentedControl(
                            items = SnapshotFilter.entries,
                            selected = snapFilter,
                            onSelect = { next ->
                                snapFilter = next
                                if (next == SnapshotFilter.FILES) {
                                    installFilter = SnapshotInstallFilter.ALL
                                }
                            },
                            label = { it.label },
                        )
                        if (snapFilter != SnapshotFilter.FILES) {
                            CoSegmentedControl(
                                items = SnapshotInstallFilter.entries,
                                selected = installFilter,
                                onSelect = { installFilter = it },
                                label = { item ->
                                    if (item == SnapshotInstallFilter.NOT_INSTALLED && appsLoaded) {
                                        "未安装 ($notInstalledCount)"
                                    } else {
                                        item.label
                                    }
                                },
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            CoSegmentedControl(
                                items = SnapshotSortField.entries,
                                selected = sortField,
                                onSelect = { field ->
                                    if (field == sortField) {
                                        sortAscending = !sortAscending
                                    } else {
                                        sortField = field
                                        sortAscending = (field == SnapshotSortField.NAME)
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
                        CoTextField(
                            value = query,
                            onValueChange = { query = it },
                            label = "搜索应用 / 模块 / 文件夹快照",
                        )
                    }
                }

                // One-tap batch restore banner when filtering remote-only (uninstalled) items
                if (snapFilter != SnapshotFilter.FILES && installFilter == SnapshotInstallFilter.NOT_INSTALLED && groups.isNotEmpty()) {
                    item(key = "uninstalled_banner") {
                        CoCard(modifier = Modifier.fillMaxWidth()) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                CoIconDisc(icon = Icons.Rounded.CloudDownload, tint = scheme.controlAccent, size = 38.dp, iconSize = 19.dp)
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = "发现 ${groups.size} 项本地未安装",
                                        style = MaterialTheme.typography.titleSmall,
                                        color = scheme.onSurface,
                                    )
                                    Text(
                                        text = "远端已有备份，默认选用每项最新快照",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = scheme.onSurfaceVariant,
                                    )
                                }
                                CoActionButton(
                                    text = "一键全选恢复",
                                    onClick = {
                                        selectedByGroup = groups.associate { it.groupKey to it.snapshots.first() }
                                        showBatchRestoreSheet = true
                                    },
                                    primary = true,
                                    minHeight = 36.dp,
                                )
                            }
                        }
                    }
                }

                // Multi-select quick action bar (defaults every group to its latest snapshot)
                if (groups.isNotEmpty()) {
                    item(key = "multiselect_bar") {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(horizontal = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                text = when {
                                    activeSelections.isEmpty() -> "勾选多选默认选中最新快照"
                                    activeSelections.size > visibleSelectedCount -> "已选 ${activeSelections.size} 项（当前 $visibleSelectedCount / ${groups.size}）"
                                    else -> "已选 $visibleSelectedCount / ${groups.size} 项"
                                },
                                style = MaterialTheme.typography.labelLarge,
                                color = scheme.onSurfaceVariant,
                                modifier = Modifier.weight(1f),
                            )
                            CoActionButton(
                                text = if (allVisibleSelected) "取消全选" else "全选最新",
                                onClick = {
                                    selectedByGroup = if (allVisibleSelected) {
                                        activeSelections - groups.map { it.groupKey }.toSet()
                                    } else {
                                        groups.filter { it.kind != "adb" }.associate { it.groupKey to it.snapshots.first() }
                                    }
                                },
                                primary = !allVisibleSelected,
                                minHeight = 32.dp,
                            )
                            CoActionButton(
                                text = "反选",
                                onClick = {
                                    val next = activeSelections.toMutableMap()
                                    for (g in groups) {
                                        if (next.containsKey(g.groupKey)) {
                                            next.remove(g.groupKey)
                                        } else {
                                            next[g.groupKey] = g.snapshots.first()
                                        }
                                    }
                                    selectedByGroup = next
                                },
                                minHeight = 32.dp,
                            )
                        }
                    }
                }

                if (uiState.loadingSnapshots) {
                    item(key = "loading") {
                        Box(Modifier.fillMaxWidth().padding(48.dp), contentAlignment = Alignment.Center) {
                            CircularProgressIndicator(color = scheme.controlAccent)
                        }
                    }
                } else if (groups.isEmpty()) {
                    item(key = "empty") {
                        val (emptyTitle, emptyDesc) = when {
                            snapFilter != SnapshotFilter.FILES && installFilter == SnapshotInstallFilter.NOT_INSTALLED && !appsLoaded ->
                                "正在扫描本地已安装应用..." to "扫描完成后将自动对比远端快照列表。"
                            snapFilter != SnapshotFilter.FILES && installFilter == SnapshotInstallFilter.NOT_INSTALLED && query.isBlank() && uiState.snapshots.isNotEmpty() ->
                                "没有缺失的未安装项目" to "当前分类下远端已备份的应用与模块均已安装在本机。"
                            else ->
                                "暂无匹配快照" to "调整筛选条件，或前往「备份」发起首次增量备份。"
                        }
                        CoCard(modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(20.dp)) {
                                Text(emptyTitle, style = MaterialTheme.typography.titleMedium, color = scheme.onSurface)
                                Spacer(Modifier.height(4.dp))
                                Text(
                                    emptyDesc,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = scheme.onSurfaceVariant,
                                )
                            }
                        }
                    }
                } else {
                    items(items = groups, key = { it.groupKey }) { group ->
                        val isExpanded = expandedKey == group.groupKey
                        val latest = group.snapshots.first()
                        val chosenSnap = activeSelections[group.groupKey]
                        val isChecked = chosenSnap != null
                        val kindTone = when (group.kind) {
                            "adb" -> StatusTone.Coral
                            "module" -> StatusTone.Amber
                            "files" -> StatusTone.Emerald
                            else -> StatusTone.Blue
                        }
                        val kindTag = when (group.kind) {
                            "adb" -> "Root 环境"
                            "module" -> "模块"
                            "files" -> "文件"
                            else -> "应用"
                        }

                        CoCard(modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .clickable {
                                            // Tapping row toggles selection (defaulting to latest snapshot) when in selection mode,
                                            // or expands history when nothing is selected.
                                            if (activeSelections.isNotEmpty()) {
                                                selectedByGroup = if (isChecked) {
                                                    activeSelections - group.groupKey
                                                } else {
                                                    activeSelections + (group.groupKey to latest)
                                                }
                                            } else {
                                                expandedKey = if (isExpanded) null else group.groupKey
                                            }
                                        }
                                        .padding(horizontal = 14.dp, vertical = 12.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Checkbox(
                                        checked = isChecked,
                                        enabled = group.kind != "adb",
                                        onCheckedChange = {
                                            if (group.kind == "adb") return@Checkbox
                                            selectedByGroup = if (isChecked) {
                                                activeSelections - group.groupKey
                                            } else {
                                                // Default to selecting the latest snapshot!
                                                activeSelections + (group.groupKey to latest)
                                            }
                                        },
                                        colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
                                    )
                                    Spacer(Modifier.width(4.dp))
                                    Column(modifier = Modifier.weight(1f)) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                            Text(
                                                text = group.displayLabel,
                                                style = MaterialTheme.typography.titleSmall,
                                                color = scheme.onSurface,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier.weight(1f, fill = false),
                                            )
                                            CoStatusPill(text = "$kindTag · ${group.snapshots.size}", tone = kindTone)
                                            if (group.isInstalled == false) {
                                                CoStatusPill(text = "未安装", tone = StatusTone.Amber)
                                            }
                                        }
                                        Text(
                                            text = group.subtitle,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = scheme.onSurfaceVariant,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        val latestIsInc = latest.isIncremental || group.snapshots.size > 1
                                        val latestSizeLabel = if (latestIsInc) {
                                            "增量 +${formatBytes(latest.dataAddedBytes)}"
                                        } else {
                                            val b = if (latest.dataAddedBytes > 0L) latest.dataAddedBytes else latest.summaryBytes
                                            if (b > 0L) "基础 ${formatBytes(b)}" else ""
                                        }
                                        val snapHint = if (chosenSnap != null) {
                                            val tag = if (chosenSnap.id == latest.id) "已选最新" else "已选 #${chosenSnap.shortId}"
                                            val chosenSize = if (chosenSnap.isIncremental || (group.snapshots.size > 1 && chosenSnap.id != group.snapshots.last().id)) {
                                                "增量 +${formatBytes(chosenSnap.dataAddedBytes)}"
                                            } else {
                                                val b = if (chosenSnap.dataAddedBytes > 0L) chosenSnap.dataAddedBytes else chosenSnap.summaryBytes
                                                if (b > 0L) "基础 ${formatBytes(b)}" else ""
                                            }
                                            listOf(tag, formatShortTime(chosenSnap.time), chosenSize).filter { it.isNotBlank() }.joinToString(" · ")
                                        } else {
                                            listOf(
                                                "最新: ${formatShortTime(latest.time)}",
                                                latest.versionName,
                                                latestSizeLabel,
                                            ).filter { it.isNotBlank() }.joinToString(" · ")
                                        }
                                        Text(
                                            text = snapHint,
                                            style = MaterialTheme.typography.labelSmall,
                                            color = if (chosenSnap != null) scheme.controlAccent else scheme.onSurfaceVariant,
                                        )
                                    }
                                    CoActionButton(
                                        text = if (isExpanded) "收起" else "历史",
                                        onClick = { expandedKey = if (isExpanded) null else group.groupKey },
                                        minHeight = 34.dp,
                                    )
                                }

                                AnimatedVisibility(visible = isExpanded) {
                                    Column(modifier = Modifier.fillMaxWidth()) {
                                        group.snapshots.forEachIndexed { idx, snap ->
                                            val isThisPicked = chosenSnap?.id == snap.id
                                            CoDivider()
                                            Row(
                                                modifier = Modifier
                                                    .fillMaxWidth()
                                                    .clickable { selectedSnap = snap }
                                                    .padding(horizontal = 14.dp, vertical = 10.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                            ) {
                                                Checkbox(
                                                    checked = isThisPicked,
                                                    onCheckedChange = {
                                                        selectedByGroup = if (isThisPicked) {
                                                            activeSelections - group.groupKey
                                                        } else {
                                                            activeSelections + (group.groupKey to snap)
                                                        }
                                                    },
                                                    colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
                                                )
                                                Spacer(Modifier.width(4.dp))
                                                Column(modifier = Modifier.weight(1f)) {
                                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                                        Text(
                                                            formatShortTime(snap.time),
                                                            style = MaterialTheme.typography.bodyMedium,
                                                            fontWeight = FontWeight.Medium,
                                                            color = scheme.onSurface,
                                                        )
                                                        Text("#${snap.shortId}", style = MonoStyle, color = scheme.onSurfaceVariant)
                                                        if (idx == 0) {
                                                            CoStatusPill(text = "最新", tone = StatusTone.Emerald)
                                                        }
                                                        val isIncSnap = snap.isIncremental || (group.snapshots.size > 1 && idx < group.snapshots.lastIndex)
                                                        val isProtectedBase = !protectedBaseDependents[snap.id].isNullOrEmpty()
                                                        when {
                                                            isProtectedBase -> CoStatusPill(text = "基准·受保护", tone = StatusTone.Amber)
                                                            snap.tags.contains("dbdelta:1") -> CoStatusPill(text = "页级增量", tone = StatusTone.Blue)
                                                            isIncSnap -> CoStatusPill(text = "增量", tone = StatusTone.Neutral)
                                                            else -> CoStatusPill(text = "基础", tone = StatusTone.Blue)
                                                        }
                                                    }
                                                    val isIncSnap = snap.isIncremental || (group.snapshots.size > 1 && idx < group.snapshots.lastIndex)
                                                    val sizeText = if (isIncSnap) {
                                                        "增量 +${formatBytes(snap.dataAddedBytes)}"
                                                    } else {
                                                        val baseBytes = if (snap.dataAddedBytes > 0L) snap.dataAddedBytes else snap.summaryBytes
                                                        if (baseBytes > 0L) "基础 ${formatBytes(baseBytes)}" else ""
                                                    }
                                                    val metaLine = buildList {
                                                        if (sizeText.isNotBlank()) add(sizeText)
                                                        if (snap.versionName.isNotBlank()) add(snap.versionName)
                                                        if (snap.hasApk) add("含 APK")
                                                        if (snap.hasExternal) add("含外部数据")
                                                    }.joinToString(" · ")
                                                    Text(
                                                        text = metaLine.ifBlank { "${snap.paths.size} 条路径" },
                                                        style = MaterialTheme.typography.bodySmall,
                                                        color = scheme.onSurfaceVariant,
                                                    )
                                                }
                                                CoActionButton(
                                                    text = "恢复",
                                                    onClick = { selectedSnap = snap },
                                                    primary = true,
                                                    minHeight = 34.dp,
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            // Floating multi-select action bar
            AnimatedVisibility(
                visible = activeSelections.isNotEmpty(),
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
                        CoActionButton(
                            text = "清空",
                            onClick = { selectedByGroup = emptyMap() },
                            minHeight = 38.dp,
                        )
                        CoActionButton(
                            text = "删除",
                            leadingIcon = Icons.Rounded.Delete,
                            onClick = { showBatchDeleteConfirm = true },
                            destructive = true,
                            minHeight = 38.dp,
                        )
                        Spacer(Modifier.weight(1f))
                        CoActionButton(
                            text = "批量恢复 (${activeSelections.size})",
                            leadingIcon = Icons.Rounded.Restore,
                            onClick = { showBatchRestoreSheet = true },
                            primary = true,
                            minHeight = 40.dp,
                        )
                    }
                }
            }
        }
    }

    // Batch restore confirmation & mode sheet
    if (showBatchRestoreSheet && activeSelections.isNotEmpty()) {
        BatchRestoreOptionsSheet(
            selectedSnapshots = activeSelections.values.toList(),
            onDismiss = { showBatchRestoreSheet = false },
            onConfirm = { appMode, moduleStageOnly, fileInPlace ->
                val snaps = activeSelections.values.toList()
                val appItems = snaps.filter { it.kind == "app" }.map { s ->
                    val resolvedMode = if (appMode == "full" && !s.hasApk) "data_only" else appMode
                    RestoreItem(s.id, s.packageName, resolvedMode)
                }
                val modItems = snaps.filter { it.kind == "module" }.map { s ->
                    ModuleRestoreItem(s.id, s.moduleId, stageOnly = moduleStageOnly)
                }
                val fileItems = snaps.filter { it.kind == "files" }.map { s ->
                    FileRestoreRequest(
                        repoId = uiState.selectedRepoId,
                        snapshotId = s.id,
                        label = s.appLabel,
                        targetDir = if (fileInPlace) "" else "/sdcard/COBackup_Restored/${s.shortId}",
                    )
                }
                viewModel.startBatchRestore(uiState.selectedRepoId, appItems, modItems, fileItems)
                showBatchRestoreSheet = false
                selectedByGroup = emptyMap()
            },
        )
    }

    if (showBatchDeleteConfirm && activeSelections.isNotEmpty()) {
        CoConfirmDialog(
            title = "批量删除 ${activeSelections.size} 份快照",
            message = "确定要从仓库中移除选中的 ${activeSelections.size} 份快照吗？此操作不可撤销（如需释放远端磁盘空间，删除后可点击 Prune）。",
            confirmText = "确认删除",
            destructive = true,
            onConfirm = {
                viewModel.deleteSnapshotsBatch(uiState.selectedRepoId, activeSelections.values.map { it.id })
                selectedByGroup = emptyMap()
                showBatchDeleteConfirm = false
            },
            onDismiss = { showBatchDeleteConfirm = false },
        )
    }

    // Single snapshot restore sheet
    val snap = selectedSnap
    if (snap != null) {
        val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
        ModalBottomSheet(
            onDismissRequest = { selectedSnap = null },
            sheetState = sheetState,
            containerColor = scheme.card,
            shape = CouiShape(28.dp, 2.5f),
        ) {
            Column(
                modifier = Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    text = "恢复 ${snap.appLabel.ifBlank { snap.packageName.ifBlank { snap.moduleId } }}",
                    style = MaterialTheme.typography.titleLarge,
                    color = scheme.onSurface,
                )
                val detailSize = buildString {
                    if (snap.isIncremental) {
                        append("增量 +${formatBytes(snap.dataAddedBytes)}")
                        if (snap.summaryBytes > 0L) append("（还原总量 ${formatBytes(snap.summaryBytes)}）")
                    } else {
                        val b = if (snap.dataAddedBytes > 0L) snap.dataAddedBytes else snap.summaryBytes
                        if (b > 0L) append("基础 ${formatBytes(b)}")
                        if (snap.summaryBytes > 0L && snap.dataAddedBytes > 0L && snap.summaryBytes != snap.dataAddedBytes) {
                            append("（还原总量 ${formatBytes(snap.summaryBytes)}）")
                        }
                    }
                }
                Text(
                    text = listOf("快照 #${snap.shortId}", formatShortTime(snap.time), detailSize).filter { it.isNotBlank() }.joinToString(" · "),
                    style = MonoStyle,
                    color = scheme.onSurfaceVariant,
                )
                Spacer(Modifier.height(4.dp))

                when (snap.kind) {
                    "adb" -> {
                        CoActionButton(
                            text = "覆盖还原至 /data/adb（自动先生成回滚包）",
                            leadingIcon = Icons.Rounded.Restore,
                            onClick = {
                                viewModel.startAdbEnvRestore(uiState.selectedRepoId, snap.id)
                                selectedSnap = null
                            },
                            primary = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        Text(
                            text = "不会清空无关目录，也不会覆盖正在运行的 COBackup 与 Root 守护进程；回滚包保存在 /sdcard/COBackup_Rollback/，还原后需重启生效。",
                            style = MaterialTheme.typography.bodySmall,
                            color = scheme.onSurfaceVariant,
                        )
                    }
                    "module" -> {
                        CoActionButton(
                            text = "直接恢复至 /data/adb/modules（推荐，重启生效）",
                            leadingIcon = Icons.Rounded.Restore,
                            onClick = {
                                viewModel.startModuleRestore(uiState.selectedRepoId, listOf(ModuleRestoreItem(snap.id, snap.moduleId, stageOnly = false)))
                                selectedSnap = null
                            },
                            primary = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        CoActionButton(
                            text = "暂存至 modules_update（安全升级槽位）",
                            onClick = {
                                viewModel.startModuleRestore(uiState.selectedRepoId, listOf(ModuleRestoreItem(snap.id, snap.moduleId, stageOnly = true)))
                                selectedSnap = null
                            },
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                    "files" -> {
                        val safeDir = "/sdcard/COBackup_Restored/${snap.shortId}"
                        CoActionButton(
                            text = "安全恢复到新目录 ($safeDir)",
                            leadingIcon = Icons.Rounded.Restore,
                            onClick = {
                                viewModel.startFileRestore(uiState.selectedRepoId, snap.id, snap.appLabel, safeDir)
                                selectedSnap = null
                            },
                            primary = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        CoActionButton(
                            text = "原路径覆盖恢复（直接还原回原始文件夹）",
                            onClick = {
                                viewModel.startFileRestore(uiState.selectedRepoId, snap.id, snap.appLabel, "")
                                selectedSnap = null
                            },
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                    else -> {
                        CoActionButton(
                            text = "完整恢复（APK + 数据 + 权限与状态）",
                            leadingIcon = Icons.Rounded.Restore,
                            onClick = {
                                viewModel.startRestore(uiState.selectedRepoId, listOf(RestoreItem(snap.id, snap.packageName, "full")))
                                selectedSnap = null
                            },
                            primary = true,
                            modifier = Modifier.fillMaxWidth(),
                        )
                        CoActionButton(
                            text = "仅恢复数据与权限（不重装 APK）",
                            onClick = {
                                viewModel.startRestore(uiState.selectedRepoId, listOf(RestoreItem(snap.id, snap.packageName, "data_only")))
                                selectedSnap = null
                            },
                            modifier = Modifier.fillMaxWidth(),
                        )
                        if (snap.hasApk) {
                            CoActionButton(
                                text = "仅安装 APK",
                                onClick = {
                                    viewModel.startRestore(uiState.selectedRepoId, listOf(RestoreItem(snap.id, snap.packageName, "apk_only")))
                                    selectedSnap = null
                                },
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                    }
                }

                CoDivider(Modifier.padding(vertical = 4.dp))
                val dependents = protectedBaseDependents[snap.id].orEmpty()
                if (dependents.isNotEmpty()) {
                    val depPreview = dependents.take(3).joinToString("、") { "#${it.shortId}" } +
                        if (dependents.size > 3) " 等 ${dependents.size} 份" else ""
                    Text(
                        text = "受保护的数据库基准快照：正被 $depPreview 页级增量快照依赖，删除前需先移除这些增量快照。",
                        style = MaterialTheme.typography.bodySmall,
                        color = Color(0xFFD97706),
                    )
                }
                CoActionButton(
                    text = if (dependents.isNotEmpty()) "删除此快照（受基准保护）" else "删除此快照",
                    leadingIcon = Icons.Rounded.Delete,
                    onClick = {
                        pendingDeleteSnap = snap
                        selectedSnap = null
                    },
                    destructive = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Spacer(Modifier.height(14.dp))
            }
        }
    }

    val delSnap = pendingDeleteSnap
    if (delSnap != null) {
        CoConfirmDialog(
            title = "删除快照 #${delSnap.shortId}",
            message = "确定要从仓库中移除该快照吗？如需彻底回收服务端空间，删除后可在仓库空间卡点击「Prune」。",
            confirmText = "确认删除",
            destructive = true,
            onConfirm = {
                viewModel.deleteSnapshot(uiState.selectedRepoId, delSnap.id)
                pendingDeleteSnap = null
            },
            onDismiss = { pendingDeleteSnap = null },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun BatchRestoreOptionsSheet(
    selectedSnapshots: List<SnapshotInfo>,
    onDismiss: () -> Unit,
    onConfirm: (appMode: String, moduleStageOnly: Boolean, fileInPlace: Boolean) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val appCount = selectedSnapshots.count { it.kind == "app" }
    val modCount = selectedSnapshots.count { it.kind == "module" }
    val fileCount = selectedSnapshots.count { it.kind == "files" }

    var appMode by remember { mutableStateOf("full") }
    var moduleStageOnly by remember { mutableStateOf(false) }
    var fileInPlace by remember { mutableStateOf(false) }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                text = "批量恢复 (${selectedSnapshots.size} 项)",
                style = MaterialTheme.typography.titleLarge,
                color = scheme.onSurface,
            )
            val summary = buildList {
                if (appCount > 0) add("应用 $appCount 项")
                if (modCount > 0) add("KSU 模块 $modCount 项")
                if (fileCount > 0) add("存储文件 $fileCount 项")
            }.joinToString(" · ")
            Text(
                text = "$summary（均按所选快照，默认最新）",
                style = MaterialTheme.typography.bodySmall,
                color = scheme.onSurfaceVariant,
            )

            if (appCount > 0) {
                val missingApkCount = selectedSnapshots.count { it.kind == "app" && !it.hasApk }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("应用恢复方式", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                        CoSegmentedControl(
                            items = listOf("full", "data_only", "apk_only"),
                            selected = appMode,
                            onSelect = { appMode = it },
                            label = {
                                when (it) {
                                    "full" -> "完整恢复"
                                    "data_only" -> "仅数据权限"
                                    else -> "仅 APK"
                                }
                            },
                        )
                        if (missingApkCount > 0 && appMode == "full") {
                            Text(
                                text = "提示：其中 $missingApkCount 个应用快照不含 APK，将自动回退为仅恢复数据。",
                                style = MaterialTheme.typography.bodySmall,
                                color = Color(0xFFD97706),
                            )
                        }
                    }
                }
            }

            if (modCount > 0 || fileCount > 0) {
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    if (modCount > 0) {
                        CoSwitchRow(
                            title = "KSU 模块暂存至 modules_update",
                            subtitle = "关闭则直接写入 /data/adb/modules，重启设备后生效",
                            checked = moduleStageOnly,
                            onCheckedChange = { moduleStageOnly = it },
                        )
                    }
                    if (modCount > 0 && fileCount > 0) CoDivider()
                    if (fileCount > 0) {
                        CoSwitchRow(
                            title = "存储文件原路径覆盖恢复",
                            subtitle = "关闭则安全恢复至 /sdcard/COBackup_Restored/<快照ID>",
                            checked = fileInPlace,
                            onCheckedChange = { fileInPlace = it },
                        )
                    }
                }
            }

            CoActionButton(
                text = "开始批量恢复 (${selectedSnapshots.size})",
                leadingIcon = Icons.Rounded.Restore,
                onClick = { onConfirm(appMode, moduleStageOnly, fileInPlace) },
                primary = true,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(12.dp))
        }
    }
}

@Composable
fun RepoSpaceMonitorBlock(
    stats: RepoStats?,
    loading: Boolean,
    onRefresh: () -> Unit,
    onPrune: () -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                if (stats != null) {
                    val savedPct = if (stats.logicalSizeBytes > stats.repoSizeBytes && stats.logicalSizeBytes > 0) {
                        ((stats.logicalSizeBytes - stats.repoSizeBytes) * 100 / stats.logicalSizeBytes).toInt()
                    } else 0
                    Text(
                        text = "仓库实占 ${formatBytes(stats.repoSizeBytes)}  ·  逻辑总量 ${formatBytes(stats.logicalSizeBytes)}",
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = scheme.onSurface,
                    )
                    Text(
                        text = "${stats.snapshotCount} 份快照 · ${stats.totalBlobCount} 数据块${if (savedPct > 0) " · 去重省 $savedPct%" else ""}",
                        style = MaterialTheme.typography.labelSmall,
                        color = scheme.onSurfaceVariant,
                    )
                } else {
                    Text(
                        text = if (loading) "正在统计远程仓库空间..." else "点击右侧刷新查看远程仓库空间",
                        style = MaterialTheme.typography.bodySmall,
                        color = scheme.onSurfaceVariant,
                    )
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                CoActionButton(
                    text = if (loading) "..." else "测空间",
                    onClick = { if (!loading) onRefresh() },
                    minHeight = 32.dp,
                )
                CoActionButton(
                    text = "Prune",
                    leadingIcon = Icons.Rounded.CleaningServices,
                    onClick = { if (!loading) onPrune() },
                    minHeight = 32.dp,
                )
            }
        }

        if (stats != null && stats.diskTotalBytes > 0L) {
            val usedFraction = (stats.diskUsedBytes.toFloat() / stats.diskTotalBytes.toFloat()).coerceIn(0f, 1f)
            LinearProgressIndicator(
                progress = { usedFraction },
                modifier = Modifier.fillMaxWidth().height(6.dp).clip(CouiCapsuleShape),
                color = if (usedFraction > 0.88f) Color(0xFFDB382C) else scheme.controlAccent,
                trackColor = scheme.outlineVariant,
            )
            Text(
                text = "远程卷可用 ${formatBytes(stats.diskFreeBytes)} / 总容量 ${formatBytes(stats.diskTotalBytes)}（已用 ${(usedFraction * 100).toInt()}%）",
                style = MaterialTheme.typography.labelSmall,
                color = scheme.onSurfaceVariant,
            )
        }
    }
}
