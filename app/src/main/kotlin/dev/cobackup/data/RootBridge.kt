package dev.cobackup.data

import com.topjohnwu.superuser.Shell
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/**
 * libsu-backed root bridge used once to read the daemon Bearer token from /data/adb/cobackup/run/token
 * and optionally launch the KernelSU/Magisk service.sh if backupd is not running yet.
 */
object RootBridge {
    private const val TOKEN_PATH = "/data/adb/cobackup/run/token"
    private const val SERVICE_SH = "/data/adb/modules/cobackup/service.sh"
    private const val SERVICE_SH_PENDING = "/data/adb/modules_update/cobackup/service.sh"

    suspend fun readDaemonToken(): Result<String> = withContext(Dispatchers.IO) {
        runCatching {
            val res = Shell.cmd("cat $TOKEN_PATH 2>/dev/null").exec()
            val tok = res.out.joinToString("\n").trim()
            if (tok.length < 32) {
                error("未找到守护进程 Token ($TOKEN_PATH)，请确认已刷入 COBackup KernelSU 模块并授予 Root 权限")
            }
            tok
        }
    }

    suspend fun startDaemonService(): Result<String> = withContext(Dispatchers.IO) {
        runCatching {
            val res = Shell.cmd(
                "if [ -f $SERVICE_SH ]; then sh $SERVICE_SH; elif [ -f $SERVICE_SH_PENDING ]; then sh $SERVICE_SH_PENDING; else echo NO_MODULE; fi; sleep 1; cat $TOKEN_PATH 2>/dev/null",
            ).exec()
            res.out.joinToString("\n").trim()
        }
    }
}
