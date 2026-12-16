package dev.cobackup

import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Apps
import androidx.compose.material.icons.rounded.Backup
import androidx.compose.material.icons.rounded.Schedule
import androidx.compose.material.icons.rounded.Settings
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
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
import androidx.compose.ui.unit.sp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.itos.coui.layout.Scaffold as CouiScaffold
import com.itos.coui.menu.ProvideCouiMenuBackdrop
import com.itos.coui.navigation.CouiNavigationItem
import com.itos.coui.navigation.NavigationBar as CouiGlassNavigationBar
import com.itos.coui.shape.CouiCapsuleShape
import com.itos.coui.theme.CouiTheme
import dev.cobackup.ui.MainViewModel
import dev.cobackup.ui.apps.AppsScreen
import dev.cobackup.ui.components.CoToastOverlay
import dev.cobackup.ui.schedules.SchedulesScreen
import dev.cobackup.ui.settings.SettingsScreen
import dev.cobackup.ui.snapshots.SnapshotsScreen
import dev.cobackup.ui.theme.COBackupTheme
import dev.cobackup.ui.theme.ThemeMode

private enum class RootTab {
    Apps,
    Snapshots,
    Schedules,
    Settings,
}

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            val viewModel: MainViewModel = viewModel()
            val uiState by viewModel.uiState.collectAsState()
            val isDark =
                when (uiState.themeMode) {
                    ThemeMode.System -> isSystemInDarkTheme()
                    ThemeMode.Light -> false
                    ThemeMode.Dark -> true
                }
            SideEffect {
                enableEdgeToEdge(
                    statusBarStyle =
                        if (isDark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                        else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
                    navigationBarStyle =
                        if (isDark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                        else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT),
                )
            }
            COBackupTheme(
                themeMode = uiState.themeMode,
                dynamicColor = uiState.dynamicColor,
                blurEnabled = uiState.blurEnabled,
            ) {
                COBackupRoot(viewModel = viewModel)
            }
        }
    }
}

@Composable
private fun COBackupRoot(viewModel: MainViewModel) {
    val uiState by viewModel.uiState.collectAsState()
    var activeTab by remember { mutableStateOf(RootTab.Apps) }

    BackHandler(enabled = activeTab != RootTab.Apps) {
        activeTab = RootTab.Apps
    }

    // Ironclad COUI-Kit rules #2 & #6:
    // ProvideCouiMenuBackdrop + com.itos.coui.layout.Scaffold with NavigationBar inside bottomBar slot.
    ProvideCouiMenuBackdrop(isolateContent = false) {
        CouiScaffold(
            modifier = Modifier.fillMaxSize(),
            containerColor = CouiTheme.colorScheme.background,
            bottomBar = {
                COBackupBottomBar(
                    current = activeTab,
                    onSelect = { activeTab = it },
                )
            },
        ) { _ ->
            Box(modifier = Modifier.fillMaxSize()) {
                AnimatedContent(
                    targetState = activeTab,
                    transitionSpec = { fadeIn(tween(180)) togetherWith fadeOut(tween(150)) },
                    label = "coBackupNav",
                ) { tab ->
                    when (tab) {
                        RootTab.Apps -> AppsScreen(uiState = uiState, viewModel = viewModel)
                        RootTab.Snapshots -> SnapshotsScreen(uiState = uiState, viewModel = viewModel)
                        RootTab.Schedules -> SchedulesScreen(uiState = uiState, viewModel = viewModel)
                        RootTab.Settings -> SettingsScreen(uiState = uiState, viewModel = viewModel)
                    }
                }

                CoToastOverlay(
                    message = uiState.toastMessage,
                    nonce = uiState.toastNonce,
                    onClear = { viewModel.clearToast() },
                    modifier = Modifier.align(Alignment.BottomCenter),
                )
            }
        }
    }
}

@Composable
private fun COBackupBottomBar(
    current: RootTab,
    onSelect: (RootTab) -> Unit,
    modifier: Modifier = Modifier,
) {
    val tabs =
        remember {
            listOf(
                Triple(RootTab.Apps, "备份", Icons.Rounded.Apps),
                Triple(RootTab.Snapshots, "快照", Icons.Rounded.Backup),
                Triple(RootTab.Schedules, "计划", Icons.Rounded.Schedule),
                Triple(RootTab.Settings, "设置", Icons.Rounded.Settings),
            )
        }
    val selectedIndex = tabs.indexOfFirst { it.first == current }.coerceAtLeast(0)

    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
        CouiGlassNavigationBar(
            modifier = modifier,
            items = tabs.map { (_, title, icon) -> CouiNavigationItem(title = title, icon = icon) },
            selectedIndex = selectedIndex,
            onSelection = { idx -> tabs.getOrNull(idx)?.let { onSelect(it.first) } },
        )
    } else {
        val bottomInset = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
        val scheme = CouiTheme.colorScheme
        val dark = CouiTheme.isDark
        Box(
            modifier =
                modifier
                    .fillMaxWidth()
                    .padding(horizontal = 20.dp)
                    .padding(bottom = bottomInset + 10.dp),
            contentAlignment = Alignment.Center,
        ) {
            Row(
                modifier =
                    Modifier.fillMaxWidth()
                        .clip(CouiCapsuleShape)
                        .background(if (dark) Color(0xEB1E1E22) else Color(0xF5FFFFFF))
                        .border(0.75.dp, if (dark) Color(0x26FFFFFF) else Color(0x14000000), CouiCapsuleShape)
                        .padding(horizontal = 8.dp, vertical = 6.dp),
                horizontalArrangement = Arrangement.SpaceEvenly,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                tabs.forEachIndexed { idx, (tab, title, icon) ->
                    val selected = idx == selectedIndex
                    val fg = if (selected) scheme.controlAccent else scheme.onSurfaceVariant
                    val pill = if (selected) scheme.controlAccent.copy(alpha = if (dark) 0.20f else 0.12f) else Color.Transparent
                    val source = remember { MutableInteractionSource() }
                    Column(
                        modifier =
                            Modifier.weight(1f)
                                .clip(CouiCapsuleShape)
                                .background(pill)
                                .clickable(interactionSource = source, indication = null) { onSelect(tab) }
                                .padding(vertical = 5.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Icon(imageVector = icon, contentDescription = title, tint = fg, modifier = Modifier.size(21.dp))
                        Spacer(Modifier.height(1.dp))
                        Text(
                            text = title,
                            color = fg,
                            fontSize = 11.sp,
                            fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}
