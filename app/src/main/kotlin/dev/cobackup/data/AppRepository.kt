package dev.cobackup.data

import android.content.Context
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.Drawable
import android.os.Build
import android.util.LruCache
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File

/**
 * High-performance PackageManager app loader with in-memory LruCache for app icons,
 * ensuring 120Hz smooth scrolling with 300+ installed packages.
 */
class AppRepository(private val context: Context) {
    private val pm: PackageManager = context.packageManager

    private val iconCache = object : LruCache<String, ImageBitmap>(180) {}

    suspend fun loadInstalledApps(): List<InstalledAppInfo> = withContext(Dispatchers.IO) {
        val packages = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            pm.getInstalledPackages(PackageManager.PackageInfoFlags.of(0))
        } else {
            @Suppress("DEPRECATION")
            pm.getInstalledPackages(0)
        }

        packages.mapNotNull { pi ->
            val appInfo = pi.applicationInfo ?: return@mapNotNull null
            if (pi.packageName == context.packageName) return@mapNotNull null

            val label = runCatching { pm.getApplicationLabel(appInfo).toString() }
                .getOrDefault(pi.packageName)
            val isSystem = (appInfo.flags and ApplicationInfo.FLAG_SYSTEM) != 0 &&
                (appInfo.flags and ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) == 0

            val apkSize = computeApkSize(appInfo)
            val versionCode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                pi.longVersionCode
            } else {
                @Suppress("DEPRECATION")
                pi.versionCode.toLong()
            }

            InstalledAppInfo(
                packageName = pi.packageName,
                label = label,
                versionName = pi.versionName.orEmpty(),
                versionCode = versionCode,
                isSystem = isSystem,
                apkSizeBytes = apkSize,
                lastUpdateTime = pi.lastUpdateTime,
            )
        }.sortedBy { it.label.lowercase() }
    }

    fun getCachedIcon(packageName: String): ImageBitmap? = iconCache.get(packageName)

    suspend fun loadAppIcon(packageName: String): ImageBitmap? {
        iconCache.get(packageName)?.let { return it }
        return withContext(Dispatchers.IO) {
            runCatching {
                val drawable = pm.getApplicationIcon(packageName)
                val bmp = drawableToBitmap(drawable, 128)
                val img = bmp.asImageBitmap()
                iconCache.put(packageName, img)
                img
            }.getOrNull()
        }
    }

    private fun computeApkSize(appInfo: ApplicationInfo): Long {
        var total = 0L
        appInfo.sourceDir?.let { total += File(it).length() }
        appInfo.splitSourceDirs?.forEach { total += File(it).length() }
        return total
    }

    private fun drawableToBitmap(drawable: Drawable, targetPx: Int): Bitmap {
        if (drawable is BitmapDrawable && drawable.bitmap != null) {
            val b = drawable.bitmap
            if (b.width <= targetPx && b.height <= targetPx) return b
            return Bitmap.createScaledBitmap(b, targetPx, targetPx, true)
        }
        val bmp = Bitmap.createBitmap(targetPx, targetPx, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bmp)
        drawable.setBounds(0, 0, targetPx, targetPx)
        drawable.draw(canvas)
        return bmp
    }
}
