package com.royhoshen2023.sipphone.ui

import android.content.res.Configuration
import android.os.SystemClock
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp
import com.royhoshen2023.sipphone.R
import com.royhoshen2023.sipphone.history.CallRecord
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.ui.tooling.preview.Preview
import com.royhoshen2023.sipphone.sip.AccountSettings
import com.royhoshen2023.sipphone.sip.AudioRoute
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.PushAvailability
import com.royhoshen2023.sipphone.sip.RegistrationProblem
import com.royhoshen2023.sipphone.sip.SetupLink
import com.royhoshen2023.sipphone.sip.SipState
import com.royhoshen2023.sipphone.sip.SipTransport

// Screens with made-up details, rendered without a phone: android preview render (debug builds only).

private val registered = SipState(registrationText = "Registered", isRegistered = true)
private val account = AccountSettings("201", "pbx.example.com", SipTransport.TCP, "secret")

@Composable
private fun Screen(content: @Composable () -> Unit) = SipPhoneTheme {
    Surface(color = MaterialTheme.colorScheme.background) { content() }
}

@Preview(name = "Keypad", widthDp = 393, heightDp = 780, showBackground = true)
@Composable
fun KeypadPreview() = Screen { KeypadScreen(registered) }

@Preview(name = "Keypad, refused network", widthDp = 393, heightDp = 780, showBackground = true,
    uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun KeypadProblemPreview() = Screen {
    KeypadScreen(SipState(registrationText = "Failed: Forbidden", problem = RegistrationProblem.REFUSED_NETWORK, lastCallError = "486 Busy Here"))
}

@Preview(name = "Account", widthDp = 393, heightDp = 1100, showBackground = true)
@Composable
fun AccountPreview() = Screen {
    AccountScreen(SipState(registrationText = "Failed: wrong password", problem = RegistrationProblem.WRONG_PASSWORD), account)
}

@Preview(name = "Account, push on", widthDp = 393, heightDp = 420, showBackground = true)
@Composable
fun AccountPushPreview() = Screen { AccountScreen(registered.copy(push = PushAvailability.ON), account) }

/** Made-up calls, dated relative to now so the times read "14:05", "Yesterday", a weekday. */
private fun sampleRecents(): List<CallRecord> {
    val now = System.currentTimeMillis()
    val hour = 3_600_000L
    fun rec(number: String, name: String, direction: CallRecord.Direction, outcome: CallRecord.Outcome, ago: Long, duration: Int = 0) =
        CallRecord(callId = "$number-$ago", number = number, name = name, direction = direction, outcome = outcome,
            date = now - ago, duration = duration)
    return listOf(
        rec("203", "Dana Levi", CallRecord.Direction.INCOMING, CallRecord.Outcome.MISSED, hour / 4),
        rec("215", "Reception", CallRecord.Direction.OUTGOING, CallRecord.Outcome.ANSWERED, 2 * hour, 185),
        rec("0521234567", "", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED, 26 * hour, 742),
        rec("207", "Workshop", CallRecord.Direction.OUTGOING, CallRecord.Outcome.CANCELLED, 30 * hour),
        rec("203", "Dana Levi", CallRecord.Direction.INCOMING, CallRecord.Outcome.DECLINED, 50 * hour),
        rec("220", "Yossi Cohen", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED_ELSEWHERE, 76 * hour),
        rec("215", "Reception", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED, 100 * hour, 64),
    )
}

@Preview(name = "Calls don't ring after closing", widthDp = 393, heightDp = 420, showBackground = true)
@Composable
fun BackgroundHelpPreview() = Screen {
    Column(Modifier.padding(16.dp)) { BackgroundHelp(startOpen = true) }
}

@Preview(name = "Recents", widthDp = 393, heightDp = 780, showBackground = true)
@Composable
fun RecentsPreview() = Screen { RecentsScreen(sampleRecents(), canCall = true, onCall = {}, onDelete = {}, onClear = {}) }

@Preview(name = "Recents, dark", widthDp = 393, heightDp = 780, showBackground = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun RecentsDarkPreview() = Screen { RecentsScreen(sampleRecents(), canCall = true, onCall = {}, onDelete = {}, onClear = {}) }

@Preview(name = "Recents, empty", widthDp = 393, heightDp = 500, showBackground = true)
@Composable
fun RecentsEmptyPreview() = Screen { RecentsScreen(emptyList(), canCall = false, onCall = {}, onDelete = {}, onClear = {}) }

@Preview(name = "Incoming call", widthDp = 393, heightDp = 780, showBackground = true)
@Composable
fun IncomingPreview() = Screen { CallScreen(SipState(phase = CallPhase.INCOMING, remoteParty = "Dana Levi"), answer = {}) }

@Preview(name = "Answered before the INVITE", widthDp = 393, heightDp = 780, showBackground = true)
@Composable
fun ConnectingPreview() = Screen {
    CallScreen(SipState(phase = CallPhase.INCOMING, remoteParty = "Dana Levi", isConnecting = true), answer = {})
}

@Preview(name = "Full-screen calls", widthDp = 393, heightDp = 500, showBackground = true)
@Composable
fun FullScreenCallsPreview() = Screen { FullScreenCallsDialog(onOpen = {}, onDismiss = {}) }

@Preview(name = "In a call", widthDp = 393, heightDp = 780, showBackground = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun ActivePreview() = Screen {
    CallScreen(
        SipState(phase = CallPhase.ACTIVE, remoteParty = "203", isMuted = true, connectedAt = SystemClock.elapsedRealtime() - 83_000,
            audioRoutes = listOf(AudioRoute.PHONE, AudioRoute.SPEAKER, AudioRoute.BLUETOOTH), audioRoute = AudioRoute.BLUETOOTH),
        answer = {},
    )
}

@Preview(name = "On hold", widthDp = 393, heightDp = 780, showBackground = true)
@Composable
fun HoldPreview() = Screen { CallScreen(SipState(phase = CallPhase.ACTIVE, remoteParty = "Front door", isOnHold = true), answer = {}) }

@Preview(name = "Setup link", widthDp = 393, heightDp = 560, showBackground = true)
@Composable
fun SetupPreview() = Screen {
    SetupDetails(SetupLink("pbx.example.com", "204", "x", SipTransport.UDP, "Reception"), replaced = "201@pbx.example.com", onSetUp = {})
}

/** The launcher icon as a round mask shows it. */
@Preview(name = "Icon", widthDp = 200, heightDp = 200)
@Composable
fun IconPreview() = Box(Modifier.size(200.dp).clip(CircleShape)) {
    Image(painterResource(R.drawable.ic_launcher_background), null, Modifier.size(200.dp))
    Image(painterResource(R.drawable.ic_launcher_foreground), null, Modifier.size(200.dp))
}
