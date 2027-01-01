package com.royhoshen2023.sipphone.ui

import android.Manifest
import android.content.pm.PackageManager
import android.os.SystemClock
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import com.royhoshen2023.sipphone.ui.icons.VolumeUp
import com.royhoshen2023.sipphone.ui.icons.BluetoothAudio
import androidx.compose.material.icons.filled.Call
import com.royhoshen2023.sipphone.ui.icons.CallEnd
import com.royhoshen2023.sipphone.ui.icons.Dialpad
import com.royhoshen2023.sipphone.ui.icons.Headset
import com.royhoshen2023.sipphone.ui.icons.Mic
import com.royhoshen2023.sipphone.ui.icons.MicOff
import com.royhoshen2023.sipphone.ui.icons.Pause
import com.royhoshen2023.sipphone.ui.icons.PhoneAndroid
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import com.royhoshen2023.sipphone.sip.AudioRoute
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.SipManager
import com.royhoshen2023.sipphone.sip.SipState
import kotlinx.coroutines.delay

/** The call: who, how it's going, the controls, and Answer/Decline or Hang up. */
@Composable
fun CallScreen(state: SipState, answer: () -> Unit = rememberAnswer()) {
    var showKeypad by rememberSaveable { mutableStateOf(false) }

    Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.surface) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().padding(16.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            Spacer(Modifier.weight(1f))
            Text(state.remoteParty, style = MaterialTheme.typography.displaySmall, fontWeight = FontWeight.SemiBold,
                maxLines = 2, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center)
            Spacer(Modifier.height(8.dp))
            Text(
                statusText(state),
                style = MaterialTheme.typography.titleMedium,
                color = if (state.isOnHold || state.isHeldByRemote) HoldOrange else MaterialTheme.colorScheme.onSurfaceVariant,
            )
            state.lastCallError?.takeIf { state.phase == CallPhase.ENDED }?.let {
                Text(it, Modifier.padding(top = 8.dp), style = MaterialTheme.typography.bodyMedium, color = HoldOrange,
                    textAlign = TextAlign.Center)
            }
            Spacer(Modifier.weight(1f))

            if (showKeypad) {
                // Tones for a menu or a door station; + isn't a tone.
                KeypadGrid { key -> if (key != "+") SipManager.sendDtmf(key[0]) }
                TextButton(onClick = { showKeypad = false }) { Text("Hide keypad") }
            } else if (state.phase == CallPhase.ACTIVE) {
                Row(horizontalArrangement = Arrangement.SpaceEvenly) {
                    CallControl(if (state.isMuted) Icons.Filled.MicOff else Icons.Filled.Mic, "Mute", active = state.isMuted) {
                        SipManager.setMuted(!state.isMuted)
                    }
                    // No tones while on hold: nobody would hear them.
                    CallControl(Icons.Filled.Dialpad, "Keypad", enabled = !state.isOnHold) { showKeypad = true }
                    AudioControl(state)
                    CallControl(Icons.Filled.Pause, "Hold", active = state.isOnHold) { SipManager.setOnHold(!state.isOnHold) }
                }
            }

            Spacer(Modifier.height(32.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(80.dp), modifier = Modifier.padding(bottom = 32.dp)) {
                val ringing = state.phase == CallPhase.INCOMING && !state.isConnecting
                RoundButton(Icons.Filled.CallEnd, if (ringing) "Decline" else "Hang up", CallRed) {
                    SipManager.hangUp()
                }
                if (ringing) RoundButton(Icons.Filled.Call, "Answer", CallGreen, answer)
            }
        }
    }
}

/** Answer, asking for the microphone first if it isn't allowed: without it the other side would hear nothing. */
@Composable
private fun rememberAnswer(): () -> Unit {
    val context = LocalContext.current
    val askMicrophone = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { SipManager.answer() }
    return {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            SipManager.answer()
        } else {
            askMicrophone.launch(Manifest.permission.RECORD_AUDIO)
        }
    }
}

@Composable
private fun statusText(state: SipState): String = when (state.phase) {
    CallPhase.INCOMING -> if (state.isConnecting) "Connecting…" else "Incoming call"
    CallPhase.OUTGOING -> "Calling…"
    CallPhase.ACTIVE -> when {
        state.isOnHold -> "On hold"
        state.isHeldByRemote -> "${state.remoteParty} put you on hold"
        else -> state.connectedAt?.let { elapsed(it) } ?: "Connected"
    }
    CallPhase.ENDED -> "Call ended"
    CallPhase.IDLE -> ""
}

/** 0:42, 12:05, 1:02:33 since the call was answered, ticking. */
@Composable
private fun elapsed(since: Long): String {
    var now by remember { mutableLongStateOf(SystemClock.elapsedRealtime()) }
    LaunchedEffect(since) {
        while (true) {
            now = SystemClock.elapsedRealtime()
            delay(1000 - (now - since) % 1000)
        }
    }
    val seconds = ((now - since) / 1000).coerceAtLeast(0)
    val h = seconds / 3600
    val m = seconds / 60 % 60
    val s = seconds % 60
    return if (h > 0) "%d:%02d:%02d".format(h, m, s) else "%d:%02d".format(m, s)
}

/** Speaker on or off; with a headset or Bluetooth device there, a choice of where the sound goes. */
@Composable
private fun AudioControl(state: SipState) {
    val choices = state.audioRoutes
    if (AudioRoute.BLUETOOTH !in choices && AudioRoute.HEADSET !in choices) {
        val on = state.audioRoute == AudioRoute.SPEAKER
        CallControl(Icons.AutoMirrored.Filled.VolumeUp, "Speaker", active = on) {
            SipManager.selectAudio(if (on) AudioRoute.PHONE else AudioRoute.SPEAKER)
        }
        return
    }
    var open by remember { mutableStateOf(false) }
    Box {
        CallControl(icon(state.audioRoute), state.audioRoute.label, active = state.audioRoute != AudioRoute.PHONE) { open = true }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            choices.forEach { route ->
                DropdownMenuItem(
                    text = { Text(route.label) },
                    leadingIcon = { Icon(icon(route), contentDescription = null) },
                    onClick = {
                        open = false
                        SipManager.selectAudio(route)
                    },
                )
            }
        }
    }
}

private fun icon(route: AudioRoute): ImageVector = when (route) {
    AudioRoute.PHONE -> Icons.Filled.PhoneAndroid
    AudioRoute.SPEAKER -> Icons.AutoMirrored.Filled.VolumeUp
    AudioRoute.BLUETOOTH -> Icons.Filled.BluetoothAudio
    AudioRoute.HEADSET -> Icons.Filled.Headset
}

@Composable
private fun CallControl(icon: ImageVector, label: String, active: Boolean = false, enabled: Boolean = true, onClick: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    Column(
        Modifier.width(84.dp).alpha(if (enabled) 1f else 0.4f),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(
            Modifier.size(64.dp).clip(CircleShape)
                .background(if (active) colors.onSurface else colors.surfaceContainerHighest)
                .clickable(enabled = enabled, role = Role.Switch, onClick = onClick)
                .semantics { contentDescription = if (active) "$label, on" else label },
            contentAlignment = Alignment.Center,
        ) {
            Icon(icon, contentDescription = null, tint = if (active) colors.surface else colors.onSurface)
        }
        Text(label, Modifier.padding(top = 6.dp), style = MaterialTheme.typography.labelMedium)
    }
}

@Composable
private fun RoundButton(icon: ImageVector, label: String, color: Color, onClick: () -> Unit) {
    Box(
        Modifier.size(76.dp).clip(CircleShape).background(color)
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, contentDescription = null, tint = Color.White, modifier = Modifier.size(34.dp))
    }
}
