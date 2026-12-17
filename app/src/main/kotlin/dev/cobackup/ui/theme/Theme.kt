package dev.cobackup.ui.theme

import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.sp
import com.itos.coui.effect.LocalCouiContourGlowEnabled
import com.itos.coui.theme.CouiPresets
import com.itos.coui.theme.CouiTheme
import com.itos.coui.theme.LocalCouiDarkTheme

enum class ThemeMode(val label: String) {
    System("跟随系统"),
    Light("浅色"),
    Dark("深色"),
}

val LocalBlurEnabled = staticCompositionLocalOf { true }

val MonoStyle =
    TextStyle(
        fontFamily = FontFamily.Monospace,
        fontSize = 12.5.sp,
        lineHeight = 18.sp,
        letterSpacing = 0.2.sp,
    )

/**
 * Pure neutral ColorOS 17 theme adapted from StarCoreTheme.kt:
 * - Omits materialTint by default so glass bars stay clean neutral ColorOS glass.
 * - Applies dark-mode HSV saturation/luminance compensation when Monet dynamicColor is enabled.
 */
@Composable
fun COBackupTheme(
    themeMode: ThemeMode = ThemeMode.System,
    dynamicColor: Boolean = false,
    blurEnabled: Boolean = true,
    content: @Composable () -> Unit,
) {
    val isDark =
        when (themeMode) {
            ThemeMode.System -> isSystemInDarkTheme()
            ThemeMode.Light -> false
            ThemeMode.Dark -> true
        }

    val context = LocalContext.current
    val baseCoui = if (isDark) CouiPresets.Dark else CouiPresets.Light

    val resolvedAccent =
        if (dynamicColor && Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            val raw =
                if (isDark) dynamicDarkColorScheme(context).primary
                else dynamicLightColorScheme(context).primary
            if (isDark) {
                val lum = 0.299f * raw.red + 0.587f * raw.green + 0.114f * raw.blue
                if (lum > 0.52f) {
                    val hsv = FloatArray(3)
                    android.graphics.Color.colorToHSV(
                        android.graphics.Color.rgb(
                            (raw.red * 255).toInt(),
                            (raw.green * 255).toInt(),
                            (raw.blue * 255).toInt(),
                        ),
                        hsv,
                    )
                    hsv[1] = (hsv[1] * 1.45f).coerceIn(0.62f, 0.92f)
                    hsv[2] = hsv[2].coerceIn(0.68f, 0.88f)
                    Color(android.graphics.Color.HSVToColor(hsv))
                } else raw
            } else raw
        } else {
            baseCoui.accent
        }

    val couiColors =
        if (!dynamicColor) {
            baseCoui.copy(
                background = if (isDark) Color(0xFF000000) else Color(0xFFF4F6FA),
                surface = if (isDark) Color(0xFF17181C) else Color(0xFFFFFFFF),
                container = if (isDark) Color(0xFF1E2026) else Color(0xFFFFFFFF),
                card = if (isDark) Color(0xFF17181C) else Color(0xFFFFFFFF),
                outlineVariant = if (isDark) Color(0x1EFFFFFF) else Color(0x12000000),
            )
        } else {
            baseCoui.copy(
                accent = resolvedAccent,
                onAccent = Color.White,
                accentOnSurface = resolvedAccent,
                checkboxAccent = resolvedAccent,
                menuCheckboxAccent = resolvedAccent,
                background = if (isDark) Color(0xFF000000) else Color(0xFFF4F6FA),
                surface = if (isDark) Color(0xFF17181C) else Color(0xFFFFFFFF),
                container = if (isDark) Color(0xFF1E2026) else Color(0xFFFFFFFF),
                card = if (isDark) Color(0xFF17181C) else Color(0xFFFFFFFF),
                outlineVariant = if (isDark) Color(0x1EFFFFFF) else Color(0x12000000),
            )
        }

    val m3Scheme =
        if (isDark) {
            darkColorScheme(
                primary = couiColors.controlAccent,
                onPrimary = Color.White,
                background = couiColors.background,
                surface = couiColors.card,
                onSurface = couiColors.onSurface,
                onSurfaceVariant = couiColors.onSurfaceVariant,
                surfaceContainer = couiColors.container,
                outlineVariant = couiColors.outlineVariant,
                error = Color(0xFFFF6B61),
            )
        } else {
            lightColorScheme(
                primary = couiColors.controlAccent,
                onPrimary = Color.White,
                background = couiColors.background,
                surface = couiColors.card,
                onSurface = couiColors.onSurface,
                onSurfaceVariant = couiColors.onSurfaceVariant,
                surfaceContainer = couiColors.container,
                outlineVariant = couiColors.outlineVariant,
                error = Color(0xFFD9382C),
            )
        }

    val typography =
        Typography(
            headlineMedium = TextStyle(fontWeight = FontWeight.Bold, fontSize = 26.sp, lineHeight = 32.sp, letterSpacing = (-0.4).sp),
            titleLarge = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 20.sp, lineHeight = 26.sp, letterSpacing = (-0.2).sp),
            titleMedium = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 16.sp, lineHeight = 22.sp),
            titleSmall = TextStyle(fontWeight = FontWeight.SemiBold, fontSize = 14.sp, lineHeight = 20.sp),
            bodyLarge = TextStyle(fontWeight = FontWeight.Normal, fontSize = 15.5.sp, lineHeight = 22.sp),
            bodyMedium = TextStyle(fontWeight = FontWeight.Normal, fontSize = 14.sp, lineHeight = 20.sp),
            bodySmall = TextStyle(fontWeight = FontWeight.Normal, fontSize = 12.5.sp, lineHeight = 17.5.sp),
            labelLarge = TextStyle(fontWeight = FontWeight.Medium, fontSize = 14.sp, lineHeight = 18.sp),
            labelMedium = TextStyle(fontWeight = FontWeight.Medium, fontSize = 12.sp, lineHeight = 16.sp),
            labelSmall = TextStyle(fontWeight = FontWeight.Medium, fontSize = 11.sp, lineHeight = 14.sp),
        )

    CompositionLocalProvider(
        LocalBlurEnabled provides blurEnabled,
        LocalCouiDarkTheme provides isDark,
        LocalCouiContourGlowEnabled provides true,
    ) {
        if (dynamicColor) {
            CouiTheme(
                darkTheme = isDark,
                colorScheme = couiColors,
                materialTint = couiColors.controlAccent,
            ) {
                MaterialTheme(colorScheme = m3Scheme, typography = typography, content = content)
            }
        } else {
            CouiTheme(
                darkTheme = isDark,
                colorScheme = couiColors,
            ) {
                MaterialTheme(colorScheme = m3Scheme, typography = typography, content = content)
            }
        }
    }
}

fun formatBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val units = arrayOf("B", "KB", "MB", "GB", "TB")
    var value = bytes.toDouble()
    var idx = 0
    while (value >= 1024.0 && idx < units.lastIndex) {
        value /= 1024.0
        idx++
    }
    return if (idx <= 1) "${value.toLong()} ${units[idx]}" else String.format("%.1f %s", value, units[idx])
}

fun formatSpeed(bps: Double): String {
    if (bps <= 1.0) return "0 B/s"
    return "${formatBytes(bps.toLong())}/s"
}

private val localDateTimeFormatter: java.time.format.DateTimeFormatter =
    java.time.format.DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")

private val zhCollator: java.text.Collator =
    java.text.Collator.getInstance(java.util.Locale.CHINA).apply {
        strength = java.text.Collator.PRIMARY
    }

fun parseIsoEpochMillis(iso: String): Long {
    if (iso.isBlank()) return 0L
    return runCatching {
        java.time.OffsetDateTime.parse(iso).toInstant().toEpochMilli()
    }.getOrElse { 0L }
}

fun compareDisplayNames(a: String, b: String): Int {
    val primary = synchronized(zhCollator) { zhCollator.compare(a, b) }
    return if (primary != 0) primary else a.compareTo(b, ignoreCase = true)
}

fun formatShortTime(iso: String): String {
    if (iso.isBlank()) return ""
    return runCatching {
        java.time.OffsetDateTime.parse(iso)
            .atZoneSameInstant(java.time.ZoneId.systemDefault())
            .format(localDateTimeFormatter)
    }.getOrElse {
        if (iso.length >= 16) iso.substring(0, 16).replace('T', ' ') else iso
    }
}
