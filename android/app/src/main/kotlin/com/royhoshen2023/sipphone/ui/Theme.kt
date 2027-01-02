package com.royhoshen2023.sipphone.ui

import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext

/** The app icon's blue. */
private val Brand = Color(0xFF2442B8)

val CallGreen = Color(0xFF1F8C3D)
val CallRed = Color(0xFFD93025)
val HoldOrange = Color(0xFFE8710A)
/** Do Not Disturb, on the Keypad and the Extensions tab (the iPhone app's purple). */
val DndPurple = Color(0xFFAF52DE)
/** An extension the PBX couldn't report on. */
val ProblemYellow = Color(0xFFF2C200)

/** Material You colours from the wallpaper on Android 12 and later; the app icon's blue before that. */
@Composable
fun SipPhoneTheme(content: @Composable () -> Unit) {
    val dark = isSystemInDarkTheme()
    val colors = when {
        Build.VERSION.SDK_INT >= 31 -> if (dark) dynamicDarkColorScheme(LocalContext.current) else dynamicLightColorScheme(LocalContext.current)
        dark -> darkColorScheme(primary = Color(0xFFB8C4FF), secondary = Color(0xFF7FD8E6))
        else -> lightColorScheme(primary = Brand, secondary = Color(0xFF0E7C8C))
    }
    MaterialTheme(colorScheme = colors, content = content)
}
