package com.royhoshen2023.sipphone.ui

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext

/**
 * What to change on this phone so a push can still start the app for a call once it's closed. Stock
 * Android (Pixel and others) needs nothing beyond not force-stopping it, but several makers add their own
 * battery savers that keep closed apps from starting. Menu names differ between versions, so the steps
 * name the usual places.
 */
internal fun backgroundHelp(manufacturer: String, app: String): List<String> {
    val general = "Don't force-stop $app in Settings: Android then keeps pushes from it until you open it again. " +
        "Keep its battery use at Optimized or Unrestricted, not Restricted."
    val maker = when (manufacturer.lowercase().trim()) {
        "samsung" -> "Samsung: Settings → Battery → Background usage limits. Make sure $app isn't under Sleeping apps " +
            "or Deep sleeping apps, and add it to Never sleeping apps."
        "xiaomi", "redmi", "poco" -> "Xiaomi: Settings → Apps → Manage apps → $app. Turn on Autostart, and set " +
            "Battery saver to No restrictions. You can also lock $app in the recent apps, so clearing them doesn't stop it."
        "huawei", "honor" -> "Huawei and Honor: Settings → Battery → App launch. Turn off Manage automatically for $app, " +
            "and allow Auto-launch, Secondary launch and Run in background."
        "oneplus", "oppo", "realme" -> "OnePlus, OPPO and realme: Settings → Apps → $app → Battery usage. Allow " +
            "background activity, and Auto launch where it's offered. Locking $app in the recent apps also helps."
        "vivo", "iqoo" -> "vivo: Settings → Battery → Background power consumption management. Allow $app to use " +
            "power in the background, and turn on Auto-start for it."
        else -> null
    }
    return listOfNotNull(maker, general)
}

/** The Help section's "calls don't ring after the app is closed" part, opened on request. */
@Composable
internal fun BackgroundHelp(startOpen: Boolean = false) {
    val context = LocalContext.current
    var open by rememberSaveable { mutableStateOf(startOpen) }
    TextButton(onClick = { open = !open }) {
        Text(if (open) "Calls don't ring after the app is closed? (hide)" else "Calls don't ring after the app is closed?")
    }
    if (open) {
        val app = context.applicationInfo.loadLabel(context.packageManager).toString()
        Text(
            "When a call comes in, your PBX wakes $app with a push. Some phones stop closed apps from starting:",
            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        backgroundHelp(Build.MANUFACTURER, app).forEach {
            Text("• $it", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        OutlinedButton(onClick = { context.startActivity(appSettings(context)) }) { Text("Open app settings") }
    }
}

private fun appSettings(context: Context) =
    Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null))
