package com.royhoshen2023.sipphone.ui

import android.Manifest
import android.app.ActivityManager
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.annotation.RequiresApi
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import com.royhoshen2023.sipphone.ui.icons.Visibility
import com.royhoshen2023.sipphone.ui.icons.VisibilityOff
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import androidx.lifecycle.compose.LifecycleResumeEffect
import com.royhoshen2023.sipphone.BuildConfig
import com.royhoshen2023.sipphone.sip.AccountSettings
import com.royhoshen2023.sipphone.sip.AppLog
import com.royhoshen2023.sipphone.sip.SipManager
import com.royhoshen2023.sipphone.sip.PushAvailability
import com.royhoshen2023.sipphone.sip.SipState
import com.royhoshen2023.sipphone.sip.SipTransport
import java.io.File

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AccountScreen(state: SipState, settings: AccountSettings, modifier: Modifier = Modifier) {
    val context = LocalContext.current
    var showPassword by rememberSaveable { mutableStateOf(false) }
    // Checked again each time the app comes back, e.g. from the settings screen.
    var resumed by remember { mutableIntStateOf(0) }
    LifecycleResumeEffect(Unit) {
        resumed++
        onPauseOrDispose {}
    }
    val missing = remember(resumed) { missingPermissions(context) }

    Column(
        modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text("Account", style = MaterialTheme.typography.headlineMedium)

        Section("Status") {
            Row(verticalAlignment = Alignment.CenterVertically) {
                StatusDot(state.isRegistered, 10)
                Text(state.registrationText, Modifier.padding(start = 10.dp), style = MaterialTheme.typography.bodyLarge)
            }
            state.problem?.let {
                Text(it.advice, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(pushText(state.push, state.pushProblem), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        Section("SIP account") {
            OutlinedTextField(
                value = settings.username,
                onValueChange = { v -> SipManager.editSettings { it.copy(username = v) } },
                label = { Text("Username / extension") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Ascii, autoCorrectEnabled = false,
                    capitalization = KeyboardCapitalization.None, imeAction = ImeAction.Next),
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = settings.password,
                onValueChange = { v -> SipManager.editSettings { it.copy(password = v) } },
                label = { Text("Password") },
                singleLine = true,
                visualTransformation = if (showPassword) VisualTransformation.None else PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, autoCorrectEnabled = false, imeAction = ImeAction.Next),
                trailingIcon = {
                    IconButton(onClick = { showPassword = !showPassword }) {
                        Icon(if (showPassword) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                            contentDescription = if (showPassword) "Hide password" else "Show password")
                    }
                },
                modifier = Modifier.fillMaxWidth(),
            )
            OutlinedTextField(
                value = settings.domain,
                onValueChange = { v -> SipManager.editSettings { it.copy(domain = v) } },
                label = { Text("Server (PBX host or IP[:port])") },
                singleLine = true,
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false,
                    capitalization = KeyboardCapitalization.None, imeAction = ImeAction.Done),
                modifier = Modifier.fillMaxWidth(),
            )
            Text("Transport", style = MaterialTheme.typography.labelLarge)
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                SipTransport.entries.forEachIndexed { i, transport ->
                    SegmentedButton(
                        selected = settings.transport == transport,
                        onClick = { SipManager.editSettings { it.copy(transport = transport) } },
                        shape = SegmentedButtonDefaults.itemShape(i, SipTransport.entries.size),
                    ) { Text(transport.label) }
                }
            }
        }

        Button(onClick = { SipManager.saveAndRegister() }, enabled = settings.trimmed().isComplete, modifier = Modifier.fillMaxWidth()) {
            Text("Save & register")
        }
        TextButton(
            onClick = { SipManager.unregister() },
            colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
            modifier = Modifier.fillMaxWidth(),
        ) { Text("Unregister") }

        if (missing.isNotEmpty()) {
            Section("Needed for calls") {
                missing.forEach { item ->
                    Text(item.title, style = MaterialTheme.typography.titleSmall)
                    Text(item.detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    OutlinedButton(onClick = { context.startActivity(item.settings) }) { Text("Open settings") }
                }
            }
        }

        Section("Help") {
            BackgroundHelp()
            Text(
                "Share log sends what the app did recently, including its messages with the PBX, so someone can " +
                    "look into a problem. It doesn't contain your password; share it only with people you trust.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            OutlinedButton(onClick = { shareLog(context) }) { Text("Share log") }
            Text("SipPhone ${BuildConfig.VERSION_NAME} (build ${BuildConfig.VERSION_CODE})", style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@Composable
private fun Section(title: String, content: @Composable () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text(title, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.primary)
        Card(Modifier.fillMaxWidth()) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) { content() }
        }
    }
}

/** Whether calls ring after the app was closed. */
private fun pushText(push: PushAvailability, problem: String?) = when (push) {
    PushAvailability.ON ->
        "Calls also ring after the app is closed, when MikoPBX has the Simple Sip Phone module 1.13 or later."
    PushAvailability.GETTING_TOKEN -> "Setting up calls while the app is closed…"
    PushAvailability.UNAVAILABLE -> "Calls ring only while the app is running: Firebase gave this phone no push " +
        "token (${problem ?: "no reason given"}). Pushes need Google Play services and an internet connection; " +
        "the app tries again each time it starts."
    PushAvailability.NOT_IN_BUILD -> "Calls ring only while the app is running: this build can't be woken by the PBX."
}

private class Missing(val title: String, val detail: String, val settings: Intent)

/** What Android must allow for calls to work, and isn't allowed yet. */
private fun missingPermissions(context: Context): List<Missing> {
    val app = Uri.fromParts("package", context.packageName, null)
    val appSettings = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, app)
    val list = mutableListOf<Missing>()
    if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) {
        list += Missing("Microphone", "Without it, the other side of a call hears nothing. Allow it under Permissions.", appSettings)
    }
    if (Build.VERSION.SDK_INT >= 33 &&
        ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
        list += Missing("Notifications", "A call rings with a notification that you answer from.",
            Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName))
    }
    if (Build.VERSION.SDK_INT >= 31 &&
        ContextCompat.checkSelfPermission(context, Manifest.permission.BLUETOOTH_CONNECT) != PackageManager.PERMISSION_GRANTED) {
        list += Missing("Nearby devices", "Lets a call use a Bluetooth headset or your car. Allow it under Permissions.", appSettings)
    }
    if (context.getSystemService(ActivityManager::class.java)?.isBackgroundRestricted == true) {
        list += Missing("Battery use", "It's set to Restricted, so Android may keep calls from reaching the app when " +
            "it isn't on screen. Set it to Optimized or Unrestricted under App battery usage.", appSettings)
    }
    if (Build.VERSION.SDK_INT >= 34 && !canRingFullScreen(context)) {
        list += Missing("Full-screen calls", "Lets a call ring on the whole screen when the phone is locked.",
            fullScreenSettings(context))
    }
    return list
}

/** Android 14+ lets an app ring on the whole screen of a locked phone only once that's allowed in Settings. */
internal fun canRingFullScreen(context: Context): Boolean =
    Build.VERSION.SDK_INT < 34 || context.getSystemService(NotificationManager::class.java)?.canUseFullScreenIntent() != false

/** The Settings page with this app's "Allow full screen notifications". */
@RequiresApi(34)
internal fun fullScreenSettings(context: Context): Intent =
    Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, Uri.fromParts("package", context.packageName, null))

private fun shareLog(context: Context) {
    val dir = File(context.cacheDir, "logs").apply { mkdirs() }
    val file = File(dir, "sipphone-log.txt")
    file.writeText(
        "SipPhone ${BuildConfig.VERSION_NAME} (build ${BuildConfig.VERSION_CODE}), Android ${Build.VERSION.RELEASE}, " +
            "${Build.MANUFACTURER} ${Build.MODEL}\n${SipManager.diagnostics()}\n\n${AppLog.text()}\n"
    )
    val uri = FileProvider.getUriForFile(context, "${context.packageName}.logs", file)
    val send = Intent(Intent.ACTION_SEND)
        .setType("text/plain")
        .putExtra(Intent.EXTRA_STREAM, uri)
        .putExtra(Intent.EXTRA_SUBJECT, "SipPhone log")
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    context.startActivity(Intent.createChooser(send, "Share log"))
}
