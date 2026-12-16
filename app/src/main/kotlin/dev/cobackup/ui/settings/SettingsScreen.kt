package dev.cobackup.ui.settings

import androidx.compose.foundation.layout.Arrangement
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Build
import androidx.compose.material.icons.rounded.CloudDone
import androidx.compose.material.icons.rounded.CloudQueue
import androidx.compose.material.icons.rounded.Description
import androidx.compose.material.icons.rounded.Refresh
import androidx.compose.material.icons.rounded.VerifiedUser
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.itos.coui.layout.Scaffold as CouiScaffold
import com.itos.coui.shape.CouiShape
import com.itos.coui.theme.CouiTheme
import com.itos.coui.topappbar.LargeTopAppBar as CouiLargeTopAppBar
import com.itos.coui.topappbar.TopAppBarButton
import dev.cobackup.data.Repo
import dev.cobackup.data.RepoUpsertRequest
import dev.cobackup.ui.MainViewModel
import dev.cobackup.ui.UiState
import dev.cobackup.ui.components.CoActionButton
import dev.cobackup.ui.components.CoCard
import dev.cobackup.ui.components.CoConfirmDialog
import dev.cobackup.ui.components.CoDivider
import dev.cobackup.ui.components.CoHeroShape
import dev.cobackup.ui.components.CoIconDisc
import dev.cobackup.ui.components.CoMenuRow
import dev.cobackup.ui.components.CoSectionTitle
import dev.cobackup.ui.components.CoSegmentedControl
import dev.cobackup.ui.components.CoStatusPill
import dev.cobackup.ui.components.CoSwitchRow
import dev.cobackup.ui.components.CoTextField
import dev.cobackup.ui.components.StatusTone
import dev.cobackup.ui.snapshots.RepoSpaceMonitorBlock
import dev.cobackup.ui.theme.LocalBlurEnabled
import dev.cobackup.ui.theme.MonoStyle
import dev.cobackup.ui.theme.ThemeMode
import dev.cobackup.ui.theme.formatShortTime

private data class ProtocolOption(val code: String, val label: String)

private val SupportedProtocols = listOf(
    ProtocolOption("rest", "Restic REST 服务器"),
    ProtocolOption("webdav", "WebDAV (Alist / 坚果云 / NAS)"),
    ProtocolOption("s3", "S3 对象存储 (OSS / COS / R2 / MinIO)"),
    ProtocolOption("sftp", "SFTP / SSH 服务器"),
    ProtocolOption("smb", "SMB2/3 局域网共享 (Windows / NAS)"),
    ProtocolOption("ftp", "FTP / FTPS 服务器"),
    ProtocolOption("local", "本地 / 外置 U 盘路径"),
    ProtocolOption("azure", "Azure Blob Storage"),
    ProtocolOption("custom", "自定义 Restic URI (gs / rclone)"),
)

@Composable
fun SettingsScreen(
    uiState: UiState,
    viewModel: MainViewModel,
) {
    val scheme = CouiTheme.colorScheme
    val dark = CouiTheme.isDark
    val blur = LocalBlurEnabled.current
    var showRepoSheet by remember { mutableStateOf(false) }
    var editingRepo by remember { mutableStateOf<Repo?>(null) }
    var pendingDeleteRepo by remember { mutableStateOf<Repo?>(null) }
    var showLogsSheet by remember { mutableStateOf(false) }

    CouiScaffold(
        modifier = Modifier.fillMaxSize(),
        containerColor = scheme.background,
        topBar = {
            CouiLargeTopAppBar(
                title = { Text("设置", fontWeight = FontWeight.Bold) },
                useCouiBlur = blur,
                actions = {
                    TopAppBarButton(
                        onClick = {
                            editingRepo = null
                            showRepoSheet = true
                        },
                    ) {
                        Icon(Icons.Rounded.Add, contentDescription = "添加仓库", modifier = Modifier.size(20.dp))
                    }
                    TopAppBarButton(onClick = { viewModel.refreshAllData() }) {
                        Icon(Icons.Rounded.Refresh, contentDescription = "刷新", modifier = Modifier.size(20.dp))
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
            // 1. Daemon Hero Status Card
            item(key = "daemon_hero") {
                CoCard(modifier = Modifier.fillMaxWidth(), shape = CoHeroShape) {
                    Column(modifier = Modifier.padding(18.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            CoIconDisc(
                                icon = Icons.Rounded.VerifiedUser,
                                tint = if (uiState.connected) {
                                    if (dark) Color(0xFF34D399) else Color(0xFF0E9F6E)
                                } else {
                                    Color(0xFFD97706)
                                },
                                size = 48.dp,
                                iconSize = 24.dp,
                            )
                            Spacer(Modifier.width(14.dp))
                            Column(modifier = Modifier.weight(1f)) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Text("COBackup 守护进程", style = MaterialTheme.typography.titleMedium, color = scheme.onSurface)
                                    CoStatusPill(
                                        text = if (uiState.connected) "在线" else "离线",
                                        tone = if (uiState.connected) StatusTone.Emerald else StatusTone.Coral,
                                        leadingDot = true,
                                    )
                                }
                                val h = uiState.health
                                if (uiState.connected && h != null) {
                                    Text("v${h.version} · ${h.resticVersion.ifBlank { "restic" }}", style = MonoStyle, color = scheme.onSurfaceVariant)
                                } else {
                                    Text(uiState.connectionError ?: "127.0.0.1:41900 未连接", style = MaterialTheme.typography.bodySmall, color = scheme.onSurfaceVariant)
                                }
                            }
                        }

                        val h = uiState.health
                        if (uiState.connected && h != null) {
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                CoStatusPill(
                                    text = if (h.wakeLockHeld) "WakeLock 持有" else "WakeLock 空闲",
                                    tone = if (h.wakeLockHeld) StatusTone.Blue else StatusTone.Neutral,
                                )
                                CoStatusPill(text = "零温控降速", tone = StatusTone.Emerald)
                                if (h.device.activeVpn) {
                                    CoStatusPill(text = "VPN 保护", tone = StatusTone.Amber)
                                }
                            }
                            val dev = h.device
                            val wifiText = if (dev.wifiConnected) "Wi-Fi ${if (dev.wifiSsid.isNotBlank()) "(${dev.wifiSsid})" else "已连"}" else "未连 Wi-Fi"
                            val timeText = if (h.serverTime.isNotBlank()) {
                                " · 时钟 ${formatShortTime(h.serverTime)} (${h.timezone.ifBlank { "Local" }})"
                            } else {
                                ""
                            }
                            Text(
                                text = "运行 ${h.uptimeSeconds}s · $wifiText · 电量 ${dev.batteryLevel}%${if (dev.charging) " 充电中" else ""}$timeText",
                                style = MaterialTheme.typography.bodySmall,
                                color = scheme.onSurfaceVariant,
                            )
                        }

                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            CoActionButton(
                                text = if (uiState.connected) "刷新状态" else "连接 / 拉起守护进程",
                                onClick = { viewModel.connectToDaemon(tryStartService = !uiState.connected) },
                                primary = true,
                                minHeight = 38.dp,
                            )
                            CoActionButton(
                                text = "审计日志 (${uiState.auditLogs.size})",
                                leadingIcon = Icons.Rounded.Description,
                                onClick = { showLogsSheet = true },
                                minHeight = 38.dp,
                            )
                        }
                    }
                }
            }

            // 2. Multi-Protocol Repositories & Space Monitoring
            item(key = "repos_title") {
                CoSectionTitle(
                    title = "备份仓库与空间监控 (${uiState.repos.size})",
                    trailing = {
                        CoActionButton(
                            text = "添加仓库",
                            leadingIcon = Icons.Rounded.Add,
                            onClick = {
                                editingRepo = null
                                showRepoSheet = true
                            },
                            minHeight = 32.dp,
                        )
                    },
                )
            }

            if (uiState.repos.isEmpty()) {
                item(key = "repos_empty") {
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(18.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text("尚未配置备份仓库", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                            Text(
                                "支持 Restic REST、WebDAV (Alist/坚果云/NAS)、S3 (OSS/COS/R2/MinIO)、SFTP、SMB、FTP、Azure 与本地目录，全程端到端加密去重。",
                                style = MaterialTheme.typography.bodySmall,
                                color = scheme.onSurfaceVariant,
                            )
                        }
                    }
                }
            } else {
                items(items = uiState.repos, key = { it.id }) { repo ->
                    val testRes = uiState.repoTestResults[repo.id]
                    val isTesting = uiState.testingRepoId == repo.id
                    val stats = uiState.repoStats[repo.id]
                    val loadingStats = uiState.loadingStatsRepoId == repo.id

                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                Row(
                                    modifier = Modifier.fillMaxWidth(),
                                    horizontalArrangement = Arrangement.SpaceBetween,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    Text(repo.name, style = MaterialTheme.typography.titleMedium, color = scheme.onSurface)
                                    CoStatusPill(text = repo.type.uppercase(), tone = StatusTone.Blue)
                                }
                                Text(text = formatRepoEndpoint(repo), style = MonoStyle, color = scheme.onSurfaceVariant)

                                if (testRes != null) {
                                    val tone = when (testRes.status) {
                                        "ok" -> StatusTone.Emerald
                                        "needs_init" -> StatusTone.Amber
                                        else -> StatusTone.Coral
                                    }
                                    CoStatusPill(text = "${testRes.message} (${testRes.latencyMs}ms)", tone = tone)
                                }

                                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    CoActionButton(
                                        text = if (isTesting) "测试中..." else "测试连接",
                                        leadingIcon = Icons.Rounded.CloudDone,
                                        onClick = { if (!isTesting) viewModel.testRepo(repo.id) },
                                        primary = true,
                                        minHeight = 36.dp,
                                    )
                                    if (testRes?.status == "needs_init") {
                                        CoActionButton(
                                            text = "一键初始化",
                                            leadingIcon = Icons.Rounded.Build,
                                            onClick = { if (!isTesting) viewModel.initRepo(repo.id) },
                                            primary = true,
                                            minHeight = 36.dp,
                                        )
                                    }
                                    CoActionButton(
                                        text = "编辑",
                                        onClick = {
                                            editingRepo = repo
                                            showRepoSheet = true
                                        },
                                        minHeight = 36.dp,
                                    )
                                    Spacer(Modifier.weight(1f))
                                    CoActionButton(
                                        text = "删除",
                                        onClick = { pendingDeleteRepo = repo },
                                        destructive = true,
                                        minHeight = 36.dp,
                                    )
                                }
                            }
                            CoDivider()
                            RepoSpaceMonitorBlock(
                                stats = stats,
                                loading = loadingStats,
                                onRefresh = { viewModel.loadRepoStats(repo.id) },
                                onPrune = { viewModel.pruneRepo(repo.id) },
                            )
                        }
                    }
                }
            }

            // 3. Backup Preferences
            item(key = "prefs_section") {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    CoSectionTitle("备份与恢复策略")
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        val cfg = uiState.config
                        CoSwitchRow(
                            title = "默认排除缓存目录",
                            subtitle = "跳过 cache / code_cache / no_backup，减少垃圾数据与耗时",
                            checked = cfg.excludeCache,
                            onCheckedChange = { v -> viewModel.updateConfig { it.copy(excludeCache = v) } },
                        )
                        CoDivider()
                        CoSwitchRow(
                            title = "恢复时保留原安装来源",
                            subtitle = "通过 pm install-create -i 还原原始商店来源",
                            checked = cfg.preserveInstaller,
                            onCheckedChange = { v -> viewModel.updateConfig { it.copy(preserveInstaller = v) } },
                        )
                        CoDivider()
                        CoSwitchRow(
                            title = "批次结束后执行一次轻量校验",
                            subtitle = "整个批量任务结束后仅执行 1 次 restic check",
                            checked = cfg.verifyAfterBatch,
                            onCheckedChange = { v -> viewModel.updateConfig { it.copy(verifyAfterBatch = v) } },
                        )
                        CoDivider()
                        CoSwitchRow(
                            title = "备份完成后发送系统通知",
                            subtitle = "后台任务结束后汇报成功/警告/失败统计",
                            checked = cfg.notifyOnComplete,
                            onCheckedChange = { v -> viewModel.updateConfig { it.copy(notifyOnComplete = v) } },
                        )
                    }
                }
            }

            // 4. Appearance
            item(key = "appearance_section") {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    CoSectionTitle("外观与玻璃质感")
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            Text("主题模式", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                            CoSegmentedControl(
                                items = ThemeMode.entries,
                                selected = uiState.themeMode,
                                onSelect = { viewModel.setThemeMode(it) },
                                label = { it.label },
                            )
                        }
                        CoDivider()
                        CoSwitchRow(
                            title = "跟随系统取色 (Monet)",
                            subtitle = "默认关闭以保持纯净中性 ColorOS 玻璃质感；开启后自动补偿深色对比度",
                            checked = uiState.dynamicColor,
                            onCheckedChange = { viewModel.setDynamicColor(it) },
                        )
                        CoDivider()
                        CoSwitchRow(
                            title = "实时毛玻璃模糊",
                            subtitle = "控制顶栏与弹窗的 ColorOS 实时折射模糊效果",
                            checked = uiState.blurEnabled,
                            onCheckedChange = { viewModel.setBlurEnabled(it) },
                        )
                    }
                }
            }
        }
    }

    if (showRepoSheet) {
        RepoEditorSheet(
            editing = editingRepo,
            onDismiss = { showRepoSheet = false },
            onSave = { existingId, req -> viewModel.saveRepo(existingId, req) { showRepoSheet = false } },
        )
    }

    if (showLogsSheet) {
        AuditLogsSheet(uiState = uiState, onDismiss = { showLogsSheet = false })
    }

    val delRepo = pendingDeleteRepo
    if (delRepo != null) {
        CoConfirmDialog(
            title = "删除仓库「${delRepo.name}」",
            message = "仅移除本地仓库配置与凭据，不会删除远程服务器上的已备份数据。",
            confirmText = "确认删除",
            destructive = true,
            onConfirm = {
                viewModel.deleteRepo(delRepo.id)
                pendingDeleteRepo = null
            },
            onDismiss = { pendingDeleteRepo = null },
        )
    }
}

private fun formatRepoEndpoint(r: Repo): String = when (r.type) {
    "local" -> r.localPath
    "rest", "webdav" -> "${r.serverUrl.trimEnd('/')}/${r.subpath}  (用户: ${r.username.ifBlank { "无" }})"
    "s3" -> "${r.serverUrl.trimEnd('/')}/${r.bucket}/${r.subpath}".trimEnd('/')
    "sftp" -> "sftp://${r.username}@${r.host}:${if (r.port > 0) r.port else 22}/${r.subpath}"
    "smb" -> "smb://${r.host}:${if (r.port > 0) r.port else 445}/${r.share}/${r.subpath}".trimEnd('/')
    "ftp" -> "${if (r.useTls) "ftps" else "ftp"}://${r.host}:${if (r.port > 0) r.port else 21}/${r.subpath}"
    "azure" -> "azure://${r.username}/${r.bucket}/${r.subpath}".trimEnd('/')
    else -> r.serverUrl
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RepoEditorSheet(
    editing: Repo?,
    onDismiss: () -> Unit,
    onSave: (existingId: String?, req: RepoUpsertRequest) -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var type by remember(editing) { mutableStateOf(editing?.type ?: "rest") }
    var name by remember(editing) { mutableStateOf(editing?.name ?: "家庭远程备份仓库") }
    var serverUrl by remember(editing) { mutableStateOf(editing?.serverUrl ?: "http://192.168.123.161:8001") }
    var host by remember(editing) { mutableStateOf(editing?.host ?: "192.168.123.161") }
    var portText by remember(editing) { mutableStateOf(if ((editing?.port ?: 0) > 0) editing!!.port.toString() else "") }
    var bucket by remember(editing) { mutableStateOf(editing?.bucket ?: "") }
    var region by remember(editing) { mutableStateOf(editing?.region ?: "") }
    var share by remember(editing) { mutableStateOf(editing?.share ?: "") }
    var domain by remember(editing) { mutableStateOf(editing?.domain ?: "") }
    var subpath by remember(editing) { mutableStateOf(editing?.subpath ?: "cobackup") }
    var username by remember(editing) { mutableStateOf(editing?.username ?: "") }
    var restPassword by remember(editing) { mutableStateOf("") }
    var privateKey by remember(editing) { mutableStateOf("") }
    var repoPassword by remember(editing) { mutableStateOf("") }
    var localPath by remember(editing) { mutableStateOf(editing?.localPath ?: "/sdcard/COBackup/repo") }
    var useTls by remember(editing) { mutableStateOf(editing?.useTls ?: false) }
    var insecureTls by remember(editing) { mutableStateOf(editing?.insecureTls ?: false) }

    val selectedProtoLabel = SupportedProtocols.firstOrNull { it.code == type }?.label ?: SupportedProtocols.first().label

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
                text = if (editing == null) "添加多协议备份仓库" else "编辑备份仓库",
                style = MaterialTheme.typography.titleLarge,
                color = scheme.onSurface,
            )

            CoCard(modifier = Modifier.fillMaxWidth()) {
                CoMenuRow(
                    title = "存储协议",
                    options = SupportedProtocols.map { it.label },
                    selected = selectedProtoLabel,
                    onSelect = { label ->
                        SupportedProtocols.firstOrNull { it.label == label }?.let { opt ->
                            type = opt.code
                            if (portText.isBlank()) {
                                portText = when (opt.code) {
                                    "sftp" -> "22"
                                    "smb" -> "445"
                                    "ftp" -> "21"
                                    else -> ""
                                }
                            }
                        }
                    },
                    icon = Icons.Rounded.CloudQueue,
                )
            }

            CoTextField(value = name, onValueChange = { name = it }, label = "仓库名称（如 home / alist / nas）")

            when (type) {
                "rest", "webdav" -> {
                    CoTextField(
                        value = serverUrl,
                        onValueChange = { serverUrl = it },
                        label = if (type == "webdav") "WebDAV 地址（如 https://nas:5244/dav）" else "REST 服务器地址（如 http://192.168.123.161:8001）",
                    )
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "仓库子路径（如 cobackup）")
                    CoTextField(value = username, onValueChange = { username = it }, label = "用户名（选填）")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "服务器密码（选填）" else "服务器密码（留空保持不变）",
                        isPassword = true,
                    )
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        CoSwitchRow(
                            title = "跳过自签名 HTTPS 证书校验",
                            checked = insecureTls,
                            onCheckedChange = { insecureTls = it },
                        )
                    }
                }

                "s3" -> {
                    CoTextField(value = serverUrl, onValueChange = { serverUrl = it }, label = "S3 Endpoint（如 https://oss-cn-hangzhou.aliyuncs.com）")
                    CoTextField(value = bucket, onValueChange = { bucket = it }, label = "Bucket 名称（必填）")
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "前缀子路径（如 cobackup）")
                    CoTextField(value = region, onValueChange = { region = it }, label = "Region（选填，如 auto / ap-guangzhou）")
                    CoTextField(value = username, onValueChange = { username = it }, label = "Access Key ID")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "Secret Access Key" else "Secret Access Key（留空保持不变）",
                        isPassword = true,
                    )
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        CoSwitchRow(title = "跳过自签名证书校验 (MinIO)", checked = insecureTls, onCheckedChange = { insecureTls = it })
                    }
                }

                "sftp" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        CoTextField(value = host, onValueChange = { host = it }, label = "SSH 主机 IP/域名", modifier = Modifier.weight(2f))
                        CoTextField(
                            value = portText,
                            onValueChange = { portText = it.filter(Char::isDigit).take(5) },
                            label = "端口 (22)",
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f),
                        )
                    }
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "远程路径（如 /volume1/backup/cobackup）")
                    CoTextField(value = username, onValueChange = { username = it }, label = "SSH 用户名")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "SSH 密码（或私钥口令）" else "SSH 密码（留空保持不变）",
                        isPassword = true,
                    )
                    CoTextField(
                        value = privateKey,
                        onValueChange = { privateKey = it },
                        label = "SSH 私钥 PEM（选填，支持免密登录）",
                        singleLine = false,
                    )
                }

                "smb" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        CoTextField(value = host, onValueChange = { host = it }, label = "SMB 主机 IP", modifier = Modifier.weight(2f))
                        CoTextField(
                            value = portText,
                            onValueChange = { portText = it.filter(Char::isDigit).take(5) },
                            label = "端口 (445)",
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f),
                        )
                    }
                    CoTextField(value = share, onValueChange = { share = it }, label = "共享名称（Share，如 Backup）")
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "共享内子目录（如 cobackup）")
                    CoTextField(value = username, onValueChange = { username = it }, label = "SMB 用户名")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "SMB 密码" else "SMB 密码（留空保持不变）",
                        isPassword = true,
                    )
                    CoTextField(value = domain, onValueChange = { domain = it }, label = "工作组 / 域（选填）")
                }

                "ftp" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        CoTextField(value = host, onValueChange = { host = it }, label = "FTP 主机 IP", modifier = Modifier.weight(2f))
                        CoTextField(
                            value = portText,
                            onValueChange = { portText = it.filter(Char::isDigit).take(5) },
                            label = "端口 (21)",
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            modifier = Modifier.weight(1f),
                        )
                    }
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "FTP 子路径（如 /cobackup）")
                    CoTextField(value = username, onValueChange = { username = it }, label = "FTP 用户名（留空 anonymous）")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "FTP 密码" else "FTP 密码（留空保持不变）",
                        isPassword = true,
                    )
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        CoSwitchRow(title = "启用 FTPS (Explicit TLS)", checked = useTls, onCheckedChange = { useTls = it })
                        if (useTls) {
                            CoDivider()
                            CoSwitchRow(title = "跳过自签名证书校验", checked = insecureTls, onCheckedChange = { insecureTls = it })
                        }
                    }
                }

                "azure" -> {
                    CoTextField(value = username, onValueChange = { username = it }, label = "Azure Account Name")
                    CoTextField(value = bucket, onValueChange = { bucket = it }, label = "Container 名称")
                    CoTextField(value = subpath, onValueChange = { subpath = it }, label = "子路径前缀")
                    CoTextField(
                        value = restPassword,
                        onValueChange = { restPassword = it },
                        label = if (editing == null) "Azure Account Key" else "Azure Account Key（留空保持不变）",
                        isPassword = true,
                    )
                }

                "local" -> {
                    CoTextField(value = localPath, onValueChange = { localPath = it }, label = "本地 / OTG 目录（如 /sdcard/COBackup/repo）")
                }

                else -> {
                    CoTextField(value = serverUrl, onValueChange = { serverUrl = it }, label = "自定义 Restic URI（如 gs:bucket:/path）")
                }
            }

            CoTextField(
                value = repoPassword,
                onValueChange = { repoPassword = it },
                label = if (editing == null) "Restic 端到端加密密码（必填）" else "Restic 加密密码（留空保持不变）",
                isPassword = true,
            )

            Spacer(Modifier.height(4.dp))
            CoActionButton(
                text = "保存仓库配置",
                onClick = {
                    onSave(
                        editing?.id,
                        RepoUpsertRequest(
                            name = name.trim(),
                            type = type,
                            serverUrl = serverUrl.trim(),
                            host = host.trim(),
                            port = portText.toIntOrNull() ?: 0,
                            bucket = bucket.trim(),
                            region = region.trim(),
                            share = share.trim(),
                            domain = domain.trim(),
                            subpath = subpath.trim(),
                            username = username.trim(),
                            restPassword = restPassword,
                            privateKey = privateKey,
                            repoPassword = repoPassword,
                            localPath = localPath.trim(),
                            useTls = useTls,
                            insecureTls = insecureTls,
                        ),
                    )
                },
                primary = true,
                modifier = Modifier.fillMaxWidth(),
            )
            Spacer(Modifier.height(14.dp))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AuditLogsSheet(
    uiState: UiState,
    onDismiss: () -> Unit,
) {
    val scheme = CouiTheme.colorScheme
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = scheme.card,
        shape = CouiShape(28.dp, 2.5f),
    ) {
        LazyColumn(
            modifier = Modifier.fillMaxWidth().navigationBarsPadding(),
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            item(key = "title") {
                Text("审计记录与实时日志", style = MaterialTheme.typography.titleLarge, color = scheme.onSurface)
            }
            if (uiState.liveLogs.isNotEmpty()) {
                item(key = "live_logs") {
                    CoCard(modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text("实时 SSE 日志", style = MaterialTheme.typography.titleSmall, color = scheme.onSurface)
                            Spacer(Modifier.height(4.dp))
                            uiState.liveLogs.takeLast(20).forEach { line ->
                                Text(text = line, style = MonoStyle, color = scheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            }
            items(items = uiState.auditLogs, key = { it.opId }) { rec ->
                CoCard(modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = "${rec.kind} #${rec.opId}",
                                style = MaterialTheme.typography.titleSmall,
                                color = scheme.onSurface,
                                maxLines = 1,
                                overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f).padding(end = 8.dp),
                            )
                            CoStatusPill(
                                text = rec.status,
                                tone = when (rec.status) {
                                    "completed" -> StatusTone.Emerald
                                    "completed_with_warnings" -> StatusTone.Amber
                                    else -> StatusTone.Coral
                                },
                            )
                        }
                        Text(
                            text = "${formatShortTime(rec.startedAt)} · 成功 ${rec.succeeded} / 警告 ${rec.warnings} / 失败 ${rec.failed}",
                            style = MaterialTheme.typography.bodySmall,
                            color = scheme.onSurfaceVariant,
                        )
                        if (rec.error.isNotBlank()) {
                            Text(text = rec.error, style = MaterialTheme.typography.bodySmall, color = Color(0xFFD93025))
                        }
                        rec.results.filter { it.status == "failed" }.take(5).forEach { f ->
                            Text(text = "✗ ${f.packageName}: ${f.message}", style = MonoStyle, color = Color(0xFFD93025))
                        }
                    }
                }
            }
            item { Spacer(Modifier.height(16.dp)) }
        }
    }
}
