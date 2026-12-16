package dev.cobackup.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.itos.coui.shape.CouiCapsuleShape
import com.itos.coui.theme.CouiTheme
import dev.cobackup.data.JobState
import dev.cobackup.ui.theme.formatBytes
import dev.cobackup.ui.theme.formatSpeed

@Composable
fun ActiveJobBanner(
    job: JobState?,
    onCancel: () -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    AnimatedVisibility(visible = job != null) {
        if (job == null) return@AnimatedVisibility
        val scheme = CouiTheme.colorScheme
        val isRunning = job.status == "running"
        val kindLabel = when (job.kind) {
            "restore" -> "应用恢复"
            "backup_modules" -> "模块备份"
            "restore_modules" -> "模块恢复"
            "backup_files" -> "文件备份"
            "restore_files" -> "文件恢复"
            else -> "备份"
        }
        val phaseLabel = when (job.phase) {
            "preparing" -> "准备中"
            "quiescing" -> "冻结应用"
            "backing_up" -> "正在增量上传"
            "restoring" -> "正在拉取快照"
            "installing" -> "安装 Split APK"
            "fixing_perms" -> "修复权限与 SELinux"
            "verifying" -> "校验仓库"
            "pruning" -> "清理旧快照"
            "done" -> when (job.status) {
                "completed" -> "${kindLabel}完成"
                "completed_with_warnings" -> "${kindLabel}完成（含警告）"
                "cancelled" -> "任务已取消"
                else -> "${kindLabel}失败"
            }
            else -> job.phase
        }

        CoCard(modifier = modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        val headline = if (isRunning) {
                            "第 ${job.currentIndex}/${job.totalCount} 个 · ${job.currentLabel.ifBlank { job.currentPkg }}"
                        } else {
                            "$phaseLabel · 成功 ${job.succeeded} / 警告 ${job.warnings} / 失败 ${job.failed}"
                        }
                        Text(
                            text = headline,
                            style = MaterialTheme.typography.titleSmall,
                            color = scheme.onSurface,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Spacer(Modifier.height(3.dp))
                        val detail = if (isRunning) {
                            buildString {
                                append(phaseLabel)
                                if (job.speedBps > 1.0) {
                                    append(" · ")
                                    append(formatSpeed(job.speedBps))
                                }
                                if (job.bytesTotal > 0L) {
                                    append(" · ")
                                    append("${formatBytes(job.bytesDone)}/${formatBytes(job.bytesTotal)}")
                                }
                                if (job.etaSeconds > 0L) {
                                    append(" · 剩余 ${job.etaSeconds}s")
                                }
                            }
                        } else {
                            job.error.ifBlank { "后台守护进程执行完毕（划掉 App 也不受影响）" }
                        }
                        Text(
                            text = detail,
                            style = MaterialTheme.typography.bodySmall,
                            color = scheme.onSurfaceVariant,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    Spacer(Modifier.width(10.dp))
                    if (isRunning) {
                        CoActionButton(
                            text = "取消",
                            onClick = onCancel,
                            destructive = true,
                            minHeight = 36.dp,
                        )
                    } else {
                        CoActionButton(
                            text = "关闭",
                            onClick = onDismiss,
                            primary = true,
                            minHeight = 36.dp,
                        )
                    }
                }
                Spacer(Modifier.height(12.dp))
                LinearProgressIndicator(
                    progress = { job.overallPercent.toFloat().coerceIn(0f, 1f) },
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(6.dp)
                        .clip(CouiCapsuleShape),
                    color = scheme.controlAccent,
                    trackColor = scheme.outlineVariant,
                )
            }
        }
    }
}
