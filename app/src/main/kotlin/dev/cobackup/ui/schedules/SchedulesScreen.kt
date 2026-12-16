package dev.cobackup.ui.schedules

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Apps
import androidx.compose.material.icons.rounded.PlayArrow
import androidx.compose.material.icons.rounded.Schedule
import androidx.compose.material.icons.rounded.Storage
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.itos.coui.layout.Scaffold as CouiScaffold
import com.itos.coui.shape.CouiShape
import com.itos.coui.theme.CouiTheme
import com.itos.coui.topappbar.LargeTopAppBar as CouiLargeTopAppBar
import com.itos.coui.topappbar.TopAppBarButton
import dev.cobackup.data.InstalledAppInfo
import dev.cobackup.data.Schedule
import dev.cobackup.ui.MainViewModel
import dev.cobackup.ui.UiState
import dev.cobackup.ui.components.CoActionButton
import dev.cobackup.ui.components.CoCard
import dev.cobackup.ui.components.CoConfirmDialog
import dev.cobackup.ui.components.CoDivider
import dev.cobackup.ui.components.CoMenuRow
import dev.cobackup.ui.components.CoNavRow
import dev.cobackup.ui.components.CoSectionTitle
import dev.cobackup.ui.components.CoSegmentedControl
import dev.cobackup.ui.components.CoStatusPill
import dev.cobackup.ui.components.CoSwitchRow
import dev.cobackup.ui.components.CoTextField
import dev.cobackup.ui.components.StatusTone
import dev.cobackup.ui.theme.LocalBlurEnabled
import dev.cobackup.ui.theme.formatShortTime

@Composable
fun SchedulesScreen(
    uiState: UiState,
    viewModel: MainViewModel,
) {
    val scheme = CouiTheme.colorScheme
    val blur = LocalBlurEnabled.current
    var editingSchedule by remember { mutableStateOf<Schedule?>(null) }
    var showEditor by remember { mutableStateOf(false) }
    var pendingDelete by remember { mutableStateOf<Schedule?>(null) }

    val repoNameById = remember(uiState.repos) {
        uiState.repos.associate { it.id to it.name }
    }
    val appLabelByPkg = remember(uiState.installedApps) {
        uiState.installedApps.associate { it.packageName to it.label }
    }

    CouiScaffold(
        modifier = Modifier.fillMaxSize(),
        containerColor = scheme.background,
        topBar = {
            CouiLargeTopAppBar(
                title = { Text("计划", fontWeight = FontWeight.Bold) },
                useCouiBlur = blur,
                actions = {
                    TopAppBarButton(
                        onClick = {
                            editingSchedule = Schedule(
                                name = "每日定时增量备份",
                                repoId = uiState.selectedRepoId.ifBlank { uiState.repos.firstOrNull()?.id.orEmpty() },
                                hour = 3,
                                minute = 30,
                                scope = "include",
                            )
                            showEditor = true
                        },
                    ) {
                        Icon(Icons.Rounded.Add, contentDescription = "新建计划", modifier = Modifier.size(20.dp))
                    }
                },
            )
        },
    ) { innerPadding ->
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = PaddingValues(
                top = innerPadding.calculateTopPadding() + 8.dp,
                bottom = innerPadding.calculateBottomPadding() + 108.dp,
                start = 16.dp,
                end = 16.dp,
            ),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            if (uiState.schedules.isEmpty()) {
                item(key = "empty") {
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(20.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text("暂无定时备份计划", style = MaterialTheme.typography.titleMedium, color = scheme.onSurface)
                            Text(
                                "由 KernelSU Root 守护进程常驻调度，按应用自动增量备份；支持自选应用 / 排除部分 / 全部用户应用，以及 Wi-Fi / 家庭 SSID / 充电 / 电量门控。",
                                style = MaterialTheme.typography.bodySmall,
                                color = scheme.onSurfaceVariant,
                            )
                            Spacer(Modifier.height(4.dp))
                            CoActionButton(
                                text = "新建定时计划",
                                leadingIcon = Icons.Rounded.Schedule,
                                onClick = {
                                    editingSchedule = Schedule(
                                        name = "每日定时增量备份",
                                        repoId = uiState.selectedRepoId.ifBlank { uiState.repos.firstOrNull()?.id.orEmpty() },
                                        hour = 3,
                                        minute = 30,
                                        scope = "include",
                                    )
                                    showEditor = true
                                },
                                primary = true,
                            )
                        }
                    }
                }
            } else {
                items(items = uiState.schedules, key = { it.id }) { sc ->
                    val timeText = String.format("%02d:%02d", sc.hour, sc.minute)
                    val repoName = repoNameById[sc.repoId] ?: sc.repoId
                    val scopeLabel = when (sc.scope) {
                        "include" -> "自选 ${sc.packages.size} 个应用"
                        "exclude" -> "排除 ${sc.packages.size} 个应用"
                        else -> "全部用户应用"
                    }
                    val gates = buildList {
                        add(scopeLabel)
                        add("按应用自动增量")
                        if (sc.requireWifi) add("仅 Wi-Fi")
                        if (sc.allowedSsids.isNotEmpty()) add("SSID: ${sc.allowedSsids.joinToString("/")}")
                        if (sc.requireCharging) add("仅充电")
                        if (sc.minBattery > 0) add("电量 ≥ ${sc.minBattery}%")
                        if (sc.keepLast > 0) add("保留 ${sc.keepLast} 份")
                    }.joinToString(" · ")

                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            CoSwitchRow(
                                title = "${sc.name}  ($timeText)",
                                subtitle = "目标: $repoName · $gates",
                                checked = sc.enabled,
                                onCheckedChange = { viewModel.toggleSchedule(sc, it) },
                            )
                            if (sc.scope == "include" && sc.packages.isNotEmpty()) {
                                val preview = sc.packages.take(4).joinToString("、") { appLabelByPkg[it] ?: it }
                                val suffix = if (sc.packages.size > 4) " 等 ${sc.packages.size} 个" else ""
                                Text(
                                    text = "备份应用: $preview$suffix",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = scheme.controlAccent,
                                    modifier = Modifier.padding(horizontal = 18.dp, vertical = 2.dp),
                                )
                            }
                            if (sc.lastRunAt != null || sc.lastMessage.isNotBlank()) {
                                Row(
                                    modifier = Modifier.padding(horizontal = 18.dp, vertical = 4.dp),
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    CoStatusPill(
                                        text = sc.lastStatus.ifBlank { "已记录" },
                                        tone = when (sc.lastStatus) {
                                            "started", "completed" -> StatusTone.Emerald
                                            "skipped", "deferred" -> StatusTone.Amber
                                            "failed" -> StatusTone.Coral
                                            else -> StatusTone.Neutral
                                        },
                                    )
                                    Text(
                                        text = "${formatShortTime(sc.lastRunAt.orEmpty())} ${sc.lastMessage}",
                                        style = MaterialTheme.typography.bodySmall,
                                        color = scheme.onSurfaceVariant,
                                    )
                                }
                                Spacer(Modifier.height(6.dp))
                            }
                            CoDivider()
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                CoActionButton(
                                    text = "立即运行",
                                    leadingIcon = Icons.Rounded.PlayArrow,
                                    onClick = { viewModel.runScheduleNow(sc.id) },
                                    primary = true,
                                    minHeight = 36.dp,
                                )
                                CoActionButton(
                                    text = "编辑",
                                    onClick = {
                                        editingSchedule = sc
                                        showEditor = true
                                    },
                                    minHeight = 36.dp,
                                )
                                Spacer(Modifier.weight(1f))
                                CoActionButton(
                                    text = "删除",
                                    onClick = { pendingDelete = sc },
                                    destructive = true,
                                    minHeight = 36.dp,
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    if (showEditor) {
        ScheduleEditorSheet(
            initial = editingSchedule,
            uiState = uiState,
            viewModel = viewModel,
            onDismiss = { showEditor = false },
            onSave = { updated -> viewModel.saveSchedule(updated) { showEditor = false } },
        )
    }

    val del = pendingDelete
    if (del != null) {
        CoConfirmDialog(
            title = "删除定时计划",
            message = "确定要删除计划「${del.name}」吗？",
            confirmText = "确认删除",
            destructive = true,
            onConfirm = {
                viewModel.deleteSchedule(del.id)
                pendingDelete = null
            },
            onDismiss = { pendingDelete = null },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ScheduleEditorSheet(
    initial: Schedule?,
    uiState: UiState,
    viewModel: MainViewModel,
    onDismiss: () -> Unit,
    onSave: (Schedule) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val base = initial ?: Schedule()
    var name by remember(initial) { mutableStateOf(base.name) }
    var repoIdx by remember(initial, uiState.repos) {
        mutableIntStateOf(uiState.repos.indexOfFirst { it.id == base.repoId }.coerceAtLeast(0))
    }
    var hourText by remember(initial) { mutableStateOf(base.hour.toString()) }
    var minuteText by remember(initial) { mutableStateOf(base.minute.toString()) }
    var scope by remember(initial) { mutableStateOf(base.scope.ifBlank { "include" }) }
    var selectedPackages by remember(initial) { mutableStateOf(base.packages.toSet()) }
    var showAppPicker by remember { mutableStateOf(false) }

    var includeApk by remember(initial) { mutableStateOf(base.includeApk) }
    var includeExternal by remember(initial) { mutableStateOf(base.includeExternal) }
    var excludeCache by remember(initial) { mutableStateOf(base.excludeCache) }
    var requireWifi by remember(initial) { mutableStateOf(base.requireWifi) }
    var ssidsText by remember(initial) { mutableStateOf(base.allowedSsids.joinToString(",")) }
    var requireCharging by remember(initial) { mutableStateOf(base.requireCharging) }
    var minBatteryText by remember(initial) { mutableStateOf(base.minBattery.toString()) }
    var keepLastText by remember(initial) { mutableStateOf(base.keepLast.toString()) }
    var autoPrune by remember(initial) { mutableStateOf(base.autoPrune) }

    val appLabelByPkg = remember(uiState.installedApps) {
        uiState.installedApps.associate { it.packageName to it.label }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Text(
                text = if (base.id.isBlank()) "新建定时计划" else "编辑定时计划",
                style = MaterialTheme.typography.titleLarge,
                color = scheme.onSurface,
            )
            CoTextField(value = name, onValueChange = { name = it }, label = "计划名称")

            if (uiState.repos.isNotEmpty()) {
                val repoNames = uiState.repos.map { it.name }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    CoMenuRow(
                        title = "目标仓库",
                        options = repoNames,
                        selected = repoNames.getOrElse(repoIdx) { repoNames.first() },
                        onSelect = { picked -> repoIdx = repoNames.indexOf(picked).coerceAtLeast(0) },
                        icon = Icons.Rounded.Storage,
                    )
                }
            }

            // App Scope Selector
            CoSectionTitle("备份应用范围（自动按应用增量）")
            CoSegmentedControl(
                items = listOf("include", "exclude", "all_user"),
                selected = scope,
                onSelect = { scope = it },
                label = {
                    when (it) {
                        "include" -> "自选应用"
                        "exclude" -> "排除部分"
                        else -> "全部用户"
                    }
                },
            )

            if (scope == "include" || scope == "exclude") {
                val preview = if (selectedPackages.isEmpty()) {
                    if (scope == "include") "尚未选择应用，请点击勾选需要定时备份的应用" else "尚未选择要排除的应用（将备份全部用户应用）"
                } else {
                    val names = selectedPackages.take(4).joinToString("、") { appLabelByPkg[it] ?: it }
                    if (selectedPackages.size > 4) "$names 等 ${selectedPackages.size} 个应用" else names
                }
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    CoNavRow(
                        title = if (scope == "include") "选择要备份的应用" else "选择要排除的应用",
                        subtitle = preview,
                        endValue = "${selectedPackages.size} 个",
                        icon = Icons.Rounded.Apps,
                        onClick = { showAppPicker = true },
                    )
                }
            }

            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                CoTextField(
                    value = hourText,
                    onValueChange = { hourText = it.filter(Char::isDigit).take(2) },
                    label = "小时 (0-23)",
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.weight(1f),
                )
                CoTextField(
                    value = minuteText,
                    onValueChange = { minuteText = it.filter(Char::isDigit).take(2) },
                    label = "分钟 (0-59)",
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.weight(1f),
                )
            }

            CoSectionTitle("内容与触发门控")
            CoCard(modifier = Modifier.fillMaxWidth()) {
                CoSwitchRow(title = "包含 APK 安装包", checked = includeApk, onCheckedChange = { includeApk = it })
                CoDivider()
                CoSwitchRow(title = "包含外部存储 (Android/data, obb, media)", checked = includeExternal, onCheckedChange = { includeExternal = it })
                CoDivider()
                CoSwitchRow(title = "排除缓存目录", checked = excludeCache, onCheckedChange = { excludeCache = it })
                CoDivider()
                CoSwitchRow(title = "仅连接 Wi-Fi 时执行", checked = requireWifi, onCheckedChange = { requireWifi = it })
                CoDivider()
                CoSwitchRow(title = "仅充电时执行", checked = requireCharging, onCheckedChange = { requireCharging = it })
                CoDivider()
                CoSwitchRow(
                    title = "清理后自动执行 Prune",
                    subtitle = "回收服务端已过期数据块",
                    checked = autoPrune,
                    onCheckedChange = { autoPrune = it },
                )
            }

            CoTextField(
                value = ssidsText,
                onValueChange = { ssidsText = it },
                label = "限定家庭 Wi-Fi SSID（选填，逗号分隔）",
            )

            Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                CoTextField(
                    value = minBatteryText,
                    onValueChange = { minBatteryText = it.filter(Char::isDigit).take(3) },
                    label = "最低电量 (%)",
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.weight(1f),
                )
                CoTextField(
                    value = keepLastText,
                    onValueChange = { keepLastText = it.filter(Char::isDigit).take(3) },
                    label = "每应用保留份数",
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                    modifier = Modifier.weight(1f),
                )
            }

            Spacer(Modifier.height(4.dp))
            val canSave = scope != "include" || selectedPackages.isNotEmpty()
            CoActionButton(
                text = if (canSave) "保存计划" else "请先选择至少 1 个应用",
                enabled = canSave,
                onClick = {
                    val repoId = uiState.repos.getOrNull(repoIdx)?.id ?: base.repoId
                    val ssids = ssidsText.split(",").map { it.trim() }.filter { it.isNotEmpty() }
                    onSave(
                        base.copy(
                            name = name.ifBlank { "定时备份" },
                            repoId = repoId,
                            hour = (hourText.toIntOrNull() ?: 3).coerceIn(0, 23),
                            minute = (minuteText.toIntOrNull() ?: 0).coerceIn(0, 59),
                            scope = scope,
                            packages = if (scope == "all_user") emptyList() else selectedPackages.sorted(),
                            includeApk = includeApk,
                            includeExternal = includeExternal,
                            excludeCache = excludeCache,
                            requireWifi = requireWifi,
                            allowedSsids = ssids,
                            requireCharging = requireCharging,
                            minBattery = (minBatteryText.toIntOrNull() ?: 0).coerceIn(0, 100),
                            keepLast = (keepLastText.toIntOrNull() ?: 5).coerceAtLeast(0),
                            autoPrune = autoPrune,
                        ),
                    )
                },
                primary = true,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(14.dp))
        }
    }

    if (showAppPicker) {
        ScheduleAppPickerSheet(
            title = if (scope == "include") "勾选需要定时备份的应用" else "勾选要排除的应用",
            apps = uiState.installedApps,
            initialSelected = selectedPackages,
            viewModel = viewModel,
            onDismiss = { showAppPicker = false },
            onConfirm = { picked ->
                selectedPackages = picked
                showAppPicker = false
            },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ScheduleAppPickerSheet(
    title: String,
    apps: List<InstalledAppInfo>,
    initialSelected: Set<String>,
    viewModel: MainViewModel,
    onDismiss: () -> Unit,
    onConfirm: (Set<String>) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var query by remember { mutableStateOf("") }
    var showSystem by remember { mutableStateOf(false) }
    var picked by remember(initialSelected) { mutableStateOf(initialSelected) }

    val visibleApps = remember(apps, query, showSystem, picked) {
        val q = query.trim().lowercase()
        apps.asSequence()
            .filter { showSystem || !it.isSystem || picked.contains(it.packageName) }
            .filter { q.isEmpty() || it.label.lowercase().contains(q) || it.packageName.lowercase().contains(q) }
            .sortedWith(compareByDescending<InstalledAppInfo> { picked.contains(it.packageName) }.thenBy { it.label.lowercase() })
            .toList()
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.85f)
                .navigationBarsPadding()
                .padding(horizontal = 16.dp, vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(title, style = MaterialTheme.typography.titleMedium, color = scheme.onSurface)
                CoStatusPill(text = "已选 ${picked.size}", tone = StatusTone.Blue)
            }

            CoTextField(value = query, onValueChange = { query = it }, label = "搜索应用名或包名")

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                CoActionButton(
                    text = if (showSystem) "隐藏系统" else "显示系统",
                    onClick = { showSystem = !showSystem },
                    minHeight = 32.dp,
                )
                CoActionButton(
                    text = "全选",
                    onClick = { picked = picked + visibleApps.map { it.packageName } },
                    minHeight = 32.dp,
                )
                CoActionButton(
                    text = "清空",
                    onClick = { picked = emptySet() },
                    minHeight = 32.dp,
                )
                Spacer(Modifier.weight(1f))
                CoActionButton(
                    text = "完成 (${picked.size})",
                    onClick = { onConfirm(picked) },
                    primary = true,
                    minHeight = 34.dp,
                )
            }

            LazyColumn(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(8.dp),
                contentPadding = PaddingValues(bottom = 16.dp),
            ) {
                items(items = visibleApps, key = { it.packageName }) { app ->
                    val isChecked = picked.contains(app.packageName)
                    PickerAppRow(
                        app = app,
                        checked = isChecked,
                        viewModel = viewModel,
                        onToggle = {
                            picked = if (isChecked) picked - app.packageName else picked + app.packageName
                        },
                    )
                }
            }
        }
    }
}

@Composable
private fun PickerAppRow(
    app: InstalledAppInfo,
    checked: Boolean,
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
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(
                modifier = Modifier
                    .size(38.dp)
                    .clip(CouiShape(10.dp, 2.5f))
                    .background(scheme.controlAccent.copy(alpha = 0.10f)),
                contentAlignment = Alignment.Center,
            ) {
                val bmp = icon
                if (bmp != null) {
                    Image(bitmap = bmp, contentDescription = app.label, modifier = Modifier.fillMaxSize())
                } else {
                    Icon(Icons.Rounded.Apps, contentDescription = null, tint = scheme.controlAccent, modifier = Modifier.size(20.dp))
                }
            }
            Spacer(Modifier.width(10.dp))
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = app.label,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = scheme.onSurface,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = app.packageName,
                    style = MaterialTheme.typography.labelSmall,
                    color = scheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Checkbox(
                checked = checked,
                onCheckedChange = { onToggle() },
                colors = CheckboxDefaults.colors(checkedColor = scheme.controlAccent),
            )
        }
    }
}
