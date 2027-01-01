package com.royhoshen2023.sipphone.ui

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccountCircle
import com.royhoshen2023.sipphone.ui.icons.Dialpad
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.ContextCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.SipManager

private enum class Tab(val label: String, val icon: ImageVector) {
    KEYPAD("Keypad", Icons.Filled.Dialpad),
    ACCOUNT("Account", Icons.Filled.AccountCircle),
}

/** The tabs, or the call while there is one (as the iPhone app's ContentView). */
@Composable
fun MainScreen() {
    val state by SipManager.state.collectAsStateWithLifecycle()
    val settings by SipManager.settings.collectAsStateWithLifecycle()
    val setup by SipManager.pendingSetup.collectAsStateWithLifecycle()
    var tab by rememberSaveable { mutableStateOf(if (settings.isComplete) Tab.KEYPAD else Tab.ACCOUNT) }
    AskForCallPermissions()

    if (state.phase != CallPhase.IDLE) {
        CallScreen(state)
        return
    }
    Scaffold(
        bottomBar = {
            NavigationBar {
                Tab.entries.forEach {
                    NavigationBarItem(
                        selected = tab == it,
                        onClick = { tab = it },
                        icon = { Icon(it.icon, contentDescription = null) },
                        label = { Text(it.label) },
                    )
                }
            }
        },
    ) { padding ->
        when (tab) {
            Tab.KEYPAD -> KeypadScreen(state, Modifier.padding(padding))
            Tab.ACCOUNT -> AccountScreen(state, settings, Modifier.padding(padding))
        }
    }
    setup?.let { SetupSheet(it, settings) { tab = Tab.ACCOUNT } }
}

/**
 * The microphone, notifications and (Android 12+) nearby devices, which linphone needs to find Bluetooth
 * headsets and cars. Asked once when the app first opens; the Account tab says what's still missing.
 * Then, once, full-screen calls (Android 14+), which only Settings can allow: without them a call on
 * a locked phone is just a notification.
 */
@Composable
private fun AskForCallPermissions() {
    val context = LocalContext.current
    var askFullScreen by rememberSaveable { mutableStateOf(false) }
    val checkFullScreen = {
        val prefs = context.getSharedPreferences("ui", Context.MODE_PRIVATE)
        if (!canRingFullScreen(context) && !prefs.getBoolean(ASKED_FULL_SCREEN, false)) {
            prefs.edit().putBoolean(ASKED_FULL_SCREEN, true).apply()
            askFullScreen = true
        }
    }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { checkFullScreen() }
    LaunchedEffect(Unit) {
        val wanted = buildList {
            add(Manifest.permission.RECORD_AUDIO)
            if (Build.VERSION.SDK_INT >= 33) add(Manifest.permission.POST_NOTIFICATIONS)
            if (Build.VERSION.SDK_INT >= 31) add(Manifest.permission.BLUETOOTH_CONNECT)
        }.filter { ContextCompat.checkSelfPermission(context, it) != PackageManager.PERMISSION_GRANTED }
        if (wanted.isNotEmpty()) ask.launch(wanted.toTypedArray()) else checkFullScreen()
    }
    if (askFullScreen) {
        FullScreenCallsDialog(
            onOpen = {
                askFullScreen = false
                if (Build.VERSION.SDK_INT >= 34) {
                    try {
                        context.startActivity(fullScreenSettings(context))
                    } catch (_: ActivityNotFoundException) {
                        // The Account tab still lists it under Missing.
                    }
                }
            },
            onDismiss = { askFullScreen = false },
        )
    }
}

private const val ASKED_FULL_SCREEN = "askedFullScreen"

@Composable
internal fun FullScreenCallsDialog(onOpen: () -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Allow full-screen calls") },
        text = {
            Text("So a call can ring on the whole screen while the phone is locked. Android keeps this in " +
                "Settings: turn on Allow full screen notifications there.")
        },
        confirmButton = { TextButton(onClick = onOpen) { Text("Open settings") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Not now") } },
    )
}
