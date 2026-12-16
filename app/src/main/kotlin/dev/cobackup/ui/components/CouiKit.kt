package dev.cobackup.ui.components

import android.graphics.Paint
import android.os.Build
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Clear
import androidx.compose.material.icons.rounded.Visibility
import androidx.compose.material.icons.rounded.VisibilityOff
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.itos.coui.dialog.CouiDialogAction
import com.itos.coui.dialog.CouiDialogActionStyle
import com.itos.coui.dialog.CouiDialogDefaults
import com.itos.coui.dialog.CouiDialogMaterial
import com.itos.coui.dialog.Dialog as CouiDialog
import com.itos.coui.dialog.InputDialog as CouiInputDialog
import com.itos.coui.effect.CouiContour
import com.itos.coui.effect.CouiContourStyle
import com.itos.coui.effect.LocalCouiContourGlowEnabled
import com.itos.coui.effect.SpotlightPreset
import com.itos.coui.effect.couiButtonFeedback
import com.itos.coui.effect.rememberCouiSpotlight
import com.itos.coui.icons.CouiIcons
import com.itos.coui.input.CouiHapticFeedback
import com.itos.coui.input.performCouiHapticFeedback
import com.itos.coui.menu.CouiMenuItem
import com.itos.coui.menu.Menu as CouiMenu
import com.itos.coui.menu.couiMenuAnchor
import com.itos.coui.menu.rememberCouiMenuAnchor
import com.itos.coui.motion.couiPressMotion
import com.itos.coui.motion.couiTouchMotion
import com.itos.coui.motion.rememberCouiPressMotion
import com.itos.coui.motion.rememberCouiTouchMotion
import com.itos.coui.shape.CouiCapsuleShape
import com.itos.coui.shape.CouiShape
import com.itos.coui.switch.Switch as CouiSwitch
import com.itos.coui.theme.CouiTheme
import dev.cobackup.ui.theme.LocalBlurEnabled
import kotlinx.coroutines.delay

val CoCardShape = CouiShape(24.dp, 2.5f)
val CoHeroShape = CouiShape(28.dp, 2.5f)
val CoInputShape = CouiShape(14.dp, 2.5f)

enum class StatusTone {
    Emerald,
    Blue,
    Amber,
    Coral,
    Neutral,
}

@Composable
fun rememberCoDialogMaterial(): CouiDialogMaterial? {
    val dark = CouiTheme.isDark
    val blur = LocalBlurEnabled.current
    return remember(dark, blur) {
        if (blur && CouiDialogDefaults.isMaterialSupported()) {
            CouiDialogDefaults.material(dark)
        } else {
            null
        }
    }
}

@Composable
fun CoCard(
    modifier: Modifier = Modifier,
    shape: Shape = CoCardShape,
    containerColor: Color = CouiTheme.colorScheme.card,
    borderColor: Color = if (CouiTheme.isDark) Color(0x1EFFFFFF) else Color(0x0D000000),
    onClick: (() -> Unit)? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val dark = CouiTheme.isDark
    val interactionSource = remember { MutableInteractionSource() }
    val motion = rememberCouiTouchMotion(onClick != null)
    val press = rememberCouiPressMotion()
    val (lightInput, drawLight) =
        rememberCouiSpotlight(
            interactive = onClick != null,
            dark = dark,
            preset = SpotlightPreset.OpaqueMedium2,
            cancelOnConsumedMove = true,
        )

    val cardModifier =
        if (onClick != null) {
            Modifier.graphicsLayer {
                    scaleX = motion.scaleX.value + press.scale.value - 1f
                    scaleY = motion.scaleY.value + press.scale.value - 1f
                    translationX = motion.translationX.value
                    translationY = motion.translationY.value
                }
                .couiTouchMotion(motion, true)
                .couiPressMotion(press, enabled = true, cancelOnConsumedMove = true)
                .then(lightInput)
                .clip(shape)
                .drawWithContent {
                    drawRect(containerColor)
                    drawContent()
                    drawLight?.invoke(this)
                }
                .border(0.75.dp, borderColor, shape)
                .couiButtonFeedback(interactionSource = interactionSource, dark = dark, enabled = true)
                .clickable(interactionSource = interactionSource, indication = null, onClick = onClick)
        } else {
            Modifier.clip(shape).background(containerColor).border(0.75.dp, borderColor, shape)
        }

    Column(modifier = modifier.then(cardModifier), content = content)
}

@Composable
fun CoIconDisc(
    icon: ImageVector,
    tint: Color,
    modifier: Modifier = Modifier,
    size: Dp = 40.dp,
    iconSize: Dp = 20.dp,
) {
    val dark = CouiTheme.isDark
    Box(
        modifier =
            modifier
                .size(size)
                .clip(CircleShape)
                .background(tint.copy(alpha = if (dark) 0.20f else 0.12f)),
        contentAlignment = Alignment.Center,
    ) {
        Icon(imageVector = icon, contentDescription = null, tint = tint, modifier = Modifier.size(iconSize))
    }
}

@Composable
fun CoStatusPill(
    text: String,
    tone: StatusTone,
    modifier: Modifier = Modifier,
    leadingDot: Boolean = false,
) {
    val dark = CouiTheme.isDark
    val scheme = CouiTheme.colorScheme
    val fg =
        when (tone) {
            StatusTone.Emerald -> if (dark) Color(0xFF34D399) else Color(0xFF0B8A5C)
            StatusTone.Blue -> scheme.controlAccent
            StatusTone.Amber -> if (dark) Color(0xFFFBBF24) else Color(0xFFB45309)
            StatusTone.Coral -> if (dark) Color(0xFFFF7A70) else Color(0xFFCF2E23)
            StatusTone.Neutral -> scheme.onSurfaceVariant
        }
    val bg =
        when (tone) {
            StatusTone.Neutral -> if (dark) Color(0x1AFFFFFF) else Color(0x0D000000)
            else -> fg.copy(alpha = if (dark) 0.18f else 0.11f)
        }

    Row(
        modifier =
            modifier
                .clip(CouiCapsuleShape)
                .background(bg)
                .padding(horizontal = 10.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        if (leadingDot) {
            Box(Modifier.size(6.dp).clip(CircleShape).background(fg))
        }
        Text(
            text = text,
            color = fg,
            style = MaterialTheme.typography.labelMedium,
            fontWeight = FontWeight.SemiBold,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
fun CoSectionTitle(
    title: String,
    modifier: Modifier = Modifier,
    trailing: (@Composable () -> Unit)? = null,
) {
    Row(
        modifier = modifier.fillMaxWidth().padding(horizontal = 6.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            text = title,
            style = MaterialTheme.typography.labelLarge,
            color = CouiTheme.colorScheme.onSurfaceVariant,
            fontWeight = FontWeight.SemiBold,
        )
        trailing?.invoke()
    }
}

@Composable
fun CoDivider(modifier: Modifier = Modifier) {
    HorizontalDivider(
        modifier = modifier.padding(horizontal = 18.dp),
        thickness = 0.6.dp,
        color = CouiTheme.colorScheme.outlineVariant,
    )
}

@Composable
fun CoActionButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    leadingIcon: ImageVector? = null,
    enabled: Boolean = true,
    primary: Boolean = false,
    destructive: Boolean = false,
    minHeight: Dp = 44.dp,
) {
    val dark = CouiTheme.isDark
    val scheme = CouiTheme.colorScheme
    val glow = LocalCouiContourGlowEnabled.current
    val isFilled = primary || destructive
    val destructiveColor = if (dark) Color(0xFFFF685E) else Color(0xFFDB382C)

    val containerColor =
        when {
            !enabled && destructive -> destructiveColor.copy(alpha = 0.28f)
            !enabled && primary -> scheme.controlAccent.copy(alpha = 0.28f)
            !enabled -> if (dark) Color(0x16FFFFFF) else Color(0x10000000)
            destructive -> destructiveColor
            primary -> scheme.controlAccent
            else -> if (dark) Color(0x22FFFFFF) else Color(0x0E000000)
        }
    val contentColor =
        when {
            !enabled && isFilled -> Color.White.copy(alpha = 0.55f)
            !enabled -> scheme.onSurface.copy(alpha = 0.36f)
            isFilled -> Color.White
            else -> scheme.onSurface
        }

    val source = remember { MutableInteractionSource() }
    val motion = rememberCouiTouchMotion(enabled)
    val press = rememberCouiPressMotion()
    val (lightInput, drawLight) =
        rememberCouiSpotlight(
            interactive = enabled,
            dark = dark,
            preset = if (isFilled) SpotlightPreset.OpaqueMedium1 else SpotlightPreset.OpaqueMedium2,
            cancelOnConsumedMove = true,
        )
    val contour =
        remember(glow) {
            if (glow && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                CouiContour(style = CouiContourStyle.Button)
            } else null
        }
    val contourPaint = remember { Paint(Paint.ANTI_ALIAS_FLAG) }

    Box(
        modifier =
            modifier
                .defaultMinSize(minHeight = minHeight)
                .graphicsLayer {
                    scaleX = motion.scaleX.value + press.scale.value - 1f
                    scaleY = motion.scaleY.value + press.scale.value - 1f
                    translationX = motion.translationX.value
                    translationY = motion.translationY.value
                }
                .couiTouchMotion(motion, enabled)
                .couiPressMotion(press, enabled, cancelOnConsumedMove = true)
                .then(lightInput)
                .clip(CouiCapsuleShape)
                .drawWithContent {
                    drawRect(containerColor)
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && contour != null) {
                        val lineAlpha =
                            if (isFilled) (if (dark) 0.25f else 0.30f)
                            else (if (dark) 0.14f else 0.55f)
                        contourPaint.shader =
                            contour.shader(
                                size = size,
                                density = density,
                                radiusPx = size.minDimension / 2f,
                                cornerWeight = 1f,
                                surfaceColor = Color.Transparent,
                                innerGlowAlpha = if (isFilled) 0.10f else 0.04f,
                                lineAlpha = lineAlpha,
                                effectAlpha = 1f,
                                lineWidthPx = 2.5f * density,
                            )
                        drawIntoCanvas {
                            it.nativeCanvas.drawRect(0f, 0f, size.width, size.height, contourPaint)
                        }
                    }
                    drawContent()
                    drawLight?.invoke(this)
                }
                .couiButtonFeedback(dark = dark, interactionSource = source, enabled = enabled)
                .clickable(
                    interactionSource = source,
                    indication = null,
                    enabled = enabled,
                    role = Role.Button,
                    onClick = onClick,
                )
                .padding(horizontal = 16.dp, vertical = 9.dp),
        contentAlignment = Alignment.Center,
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.Center) {
            if (leadingIcon != null) {
                Icon(imageVector = leadingIcon, contentDescription = null, tint = contentColor, modifier = Modifier.size(18.dp))
                if (text.isNotEmpty()) Spacer(Modifier.width(6.dp))
            }
            if (text.isNotEmpty()) {
                Text(
                    text = text,
                    color = contentColor,
                    fontSize = 14.5.sp,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
fun CoNavRow(
    title: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    endValue: String? = null,
    icon: ImageVector? = null,
    iconTint: Color = CouiTheme.colorScheme.controlAccent,
    showChevron: Boolean = true,
) {
    val scheme = CouiTheme.colorScheme
    Row(
        modifier =
            modifier
                .fillMaxWidth()
                .clickable(onClick = onClick)
                .padding(horizontal = 18.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        if (icon != null) {
            CoIconDisc(icon = icon, tint = iconTint, size = 38.dp, iconSize = 19.dp)
            Spacer(Modifier.width(14.dp))
        }
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.bodyLarge,
                fontWeight = FontWeight.Medium,
                color = scheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!subtitle.isNullOrBlank()) {
                Spacer(Modifier.height(2.dp))
                Text(
                    text = subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = scheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (!endValue.isNullOrBlank()) {
            Spacer(Modifier.width(10.dp))
            Text(
                text = endValue,
                style = MaterialTheme.typography.bodyMedium,
                color = scheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (showChevron) {
            Spacer(Modifier.width(6.dp))
            Icon(
                imageVector = CouiIcons.Filled.Next,
                contentDescription = null,
                tint = scheme.onSurfaceVariant.copy(alpha = 0.65f),
                modifier = Modifier.size(16.dp),
            )
        }
    }
}

@Composable
fun CoMenuRow(
    title: String,
    options: List<String>,
    selected: String,
    onSelect: (String) -> Unit,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    icon: ImageVector? = null,
    iconTint: Color = CouiTheme.colorScheme.controlAccent,
) {
    var expanded by remember { mutableStateOf(false) }
    val anchor = rememberCouiMenuAnchor()
    val menuItems =
        remember(options, selected) {
            options.map { option ->
                CouiMenuItem(value = option, text = option, selected = option == selected)
            }
        }

    Box(modifier = modifier.fillMaxWidth().couiMenuAnchor(anchor)) {
        CoNavRow(
            title = title,
            subtitle = subtitle,
            endValue = selected,
            icon = icon,
            iconTint = iconTint,
            onClick = { expanded = true },
        )
        CouiMenu(
            expanded = expanded,
            onDismissRequest = { expanded = false },
            anchor = anchor,
            items = menuItems,
            onItemClick = { item ->
                expanded = false
                onSelect(item.value)
            },
        )
    }
}

@Composable
fun CoSwitchRow(
    title: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    enabled: Boolean = true,
) {
    val scheme = CouiTheme.colorScheme
    val view = LocalView.current

    Row(
        modifier =
            modifier
                .fillMaxWidth()
                .alpha(if (enabled) 1f else 0.56f)
                .clickable(enabled = enabled) {
                    view.performCouiHapticFeedback(CouiHapticFeedback.Switch)
                    onCheckedChange(!checked)
                }
                .padding(horizontal = 18.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                style = MaterialTheme.typography.bodyLarge,
                fontWeight = FontWeight.Medium,
                color = scheme.onSurface,
            )
            if (!subtitle.isNullOrBlank()) {
                Spacer(Modifier.height(3.dp))
                Text(
                    text = subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = scheme.onSurfaceVariant,
                )
            }
        }
        Spacer(Modifier.width(14.dp))
        // Non-null onCheckedChange preserves COUI Switch drag physics + haptic feedback
        CouiSwitch(
            checked = checked,
            onCheckedChange = { next ->
                view.performCouiHapticFeedback(CouiHapticFeedback.Switch)
                onCheckedChange(next)
            },
            enabled = enabled,
        )
    }
}

@Composable
fun <T> CoSegmentedControl(
    items: List<T>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    label: (T) -> String,
) {
    val dark = CouiTheme.isDark
    val scheme = CouiTheme.colorScheme
    val trackBg = if (dark) Color(0x1CFFFFFF) else Color(0x0E000000)
    val activeBg = if (dark) Color(0xFF2B2D35) else Color.White
    val activeBorder = if (dark) Color(0x28FFFFFF) else Color(0x12000000)

    Row(
        modifier =
            modifier
                .fillMaxWidth()
                .clip(CouiCapsuleShape)
                .background(trackBg)
                .padding(4.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        items.forEach { item ->
            val isSelected = item == selected
            val bg by animateColorAsState(if (isSelected) activeBg else Color.Transparent, label = "segBg")
            val fg by animateColorAsState(if (isSelected) scheme.onSurface else scheme.onSurfaceVariant, label = "segFg")
            val motion = rememberCouiTouchMotion(true)
            val source = remember { MutableInteractionSource() }
            Box(
                modifier =
                    Modifier.weight(1f)
                        .graphicsLayer {
                            scaleX = motion.scaleX.value
                            scaleY = motion.scaleY.value
                            translationX = motion.translationX.value
                            translationY = motion.translationY.value
                        }
                        .couiTouchMotion(motion, true)
                        .clip(CouiCapsuleShape)
                        .background(bg)
                        .then(if (isSelected) Modifier.border(0.75.dp, activeBorder, CouiCapsuleShape) else Modifier)
                        .clickable(interactionSource = source, indication = null) { onSelect(item) }
                        .padding(vertical = 8.dp, horizontal = 6.dp),
                contentAlignment = Alignment.Center,
            ) {
                CompositionLocalProvider(LocalContentColor provides fg) {
                    Text(
                        text = label(item),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
fun CoTextField(
    value: String,
    onValueChange: (String) -> Unit,
    label: String,
    modifier: Modifier = Modifier,
    isPassword: Boolean = false,
    singleLine: Boolean = true,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
) {
    val scheme = CouiTheme.colorScheme
    val dark = CouiTheme.isDark
    var passwordVisible by remember { mutableStateOf(false) }

    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        label = { Text(label) },
        singleLine = singleLine,
        shape = CoInputShape,
        keyboardOptions = keyboardOptions,
        visualTransformation = if (isPassword && !passwordVisible) PasswordVisualTransformation() else VisualTransformation.None,
        trailingIcon = {
            if (isPassword) {
                IconButton(onClick = { passwordVisible = !passwordVisible }) {
                    Icon(
                        imageVector = if (passwordVisible) Icons.Rounded.VisibilityOff else Icons.Rounded.Visibility,
                        contentDescription = null,
                        tint = scheme.onSurfaceVariant,
                    )
                }
            } else if (value.isNotEmpty()) {
                IconButton(onClick = { onValueChange("") }) {
                    Icon(
                        imageVector = Icons.Rounded.Clear,
                        contentDescription = "清除",
                        tint = scheme.onSurfaceVariant,
                    )
                }
            }
        },
        colors = OutlinedTextFieldDefaults.colors(
            focusedBorderColor = scheme.controlAccent,
            unfocusedBorderColor = if (dark) Color(0x2AFFFFFF) else Color(0x20000000),
            focusedContainerColor = if (dark) Color(0xFF1E2026) else Color(0xFFF8F9FC),
            unfocusedContainerColor = if (dark) Color(0xFF1E2026) else Color(0xFFF8F9FC),
            focusedTextColor = scheme.onSurface,
            unfocusedTextColor = scheme.onSurface,
        ),
        modifier = modifier.fillMaxWidth(),
    )
}

@Composable
fun CoConfirmDialog(
    title: String,
    message: String,
    confirmText: String,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
    dismissText: String = "取消",
    destructive: Boolean = false,
) {
    val dark = CouiTheme.isDark
    val destructiveColors =
        remember(dark) {
            CouiDialogDefaults.primaryActionColors(CouiDialogDefaults.colors(dark).destructive)
        }
    CouiDialog(
        onDismissRequest = onDismiss,
        title = title,
        message = message,
        material = rememberCoDialogMaterial(),
        confirmAction =
            CouiDialogAction(
                text = confirmText,
                style = CouiDialogActionStyle.Primary,
                colors = if (destructive) destructiveColors else null,
                onClick = onConfirm,
            ),
        dismissAction = CouiDialogAction(text = dismissText, onClick = onDismiss),
    )
}

@Composable
fun CoTextEditDialog(
    title: String,
    initialValue: String,
    hint: String,
    confirmText: String = "确认",
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    var field by remember(initialValue) {
        mutableStateOf(TextFieldValue(initialValue, TextRange(initialValue.length)))
    }
    CouiInputDialog(
        value = field,
        onValueChange = { field = it },
        onDismissRequest = onDismiss,
        title = title,
        message = hint,
        clearContentDescription = "清除",
        material = rememberCoDialogMaterial(),
        confirmAction =
            CouiDialogAction(
                text = confirmText,
                style = CouiDialogActionStyle.Primary,
                onClick = {
                    onConfirm(field.text.trim())
                    onDismiss()
                },
            ),
        dismissAction = CouiDialogAction(text = "取消", onClick = onDismiss),
    )
}

@Composable
fun CoToastOverlay(
    message: String?,
    nonce: Int,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    LaunchedEffect(nonce, message) {
        if (message != null) {
            delay(2600)
            onClear()
        }
    }
    val dark = CouiTheme.isDark
    AnimatedVisibility(
        visible = message != null,
        enter = fadeIn() + slideInVertically { it / 2 },
        exit = fadeOut() + slideOutVertically { it / 2 },
        modifier = modifier,
    ) {
        Box(
            modifier =
                Modifier.navigationBarsPadding()
                    .padding(bottom = 98.dp, start = 24.dp, end = 24.dp)
                    .clip(CouiCapsuleShape)
                    .background(if (dark) Color(0xF025272E) else Color(0xEB1E222B))
                    .border(0.75.dp, Color(0x28FFFFFF), CouiCapsuleShape)
                    .padding(horizontal = 18.dp, vertical = 11.dp),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                text = message.orEmpty(),
                color = Color.White,
                style = MaterialTheme.typography.labelLarge,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}
