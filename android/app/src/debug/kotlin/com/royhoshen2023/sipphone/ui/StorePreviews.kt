package com.royhoshen2023.sipphone.ui

import android.content.res.Configuration
import android.os.SystemClock
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.tooling.preview.Preview
import com.royhoshen2023.sipphone.AppTab
import com.royhoshen2023.sipphone.history.CallRecord
import com.royhoshen2023.sipphone.sip.AccountSettings
import com.royhoshen2023.sipphone.sip.AudioRoute
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.PushAvailability
import com.royhoshen2023.sipphone.sip.SipState
import com.royhoshen2023.sipphone.sip.SipTransport

// The Google Play screenshots' screens (design/play-store/README.md): whole screens with the tab bar, dark,
// (the previews set night mode), with made-up names. Rendered with android preview render, then framed and captioned by design/play-store/src.

private const val PHONE = "spec:width=393dp,height=852dp,dpi=420"
private val online = SipState(registrationText = "Registered", isRegistered = true, push = PushAvailability.ON)
private val demoAccount = AccountSettings("201", "pbx.example.com", SipTransport.TCP, "secret")

@Composable
private fun Dark(content: @Composable () -> Unit) = SipPhoneTheme {
    Surface(color = MaterialTheme.colorScheme.background) { content() }
}

private fun storeRecents(): List<CallRecord> {
    val now = System.currentTimeMillis()
    val hour = 3_600_000L
    fun rec(number: String, name: String, direction: CallRecord.Direction, outcome: CallRecord.Outcome, ago: Long, duration: Int = 0) =
        CallRecord(callId = "$number-$ago", number = number, name = name, direction = direction, outcome = outcome,
            date = now - ago, duration = duration)
    return listOf(
        rec("203", "Dana Levi", CallRecord.Direction.INCOMING, CallRecord.Outcome.MISSED, hour / 4),
        rec("215", "Reception", CallRecord.Direction.OUTGOING, CallRecord.Outcome.ANSWERED, 2 * hour, 185),
        rec("209", "Workshop", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED, 4 * hour, 47),
        rec("0521234567", "", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED, 26 * hour, 742),
        rec("207", "Warehouse", CallRecord.Direction.OUTGOING, CallRecord.Outcome.CANCELLED, 30 * hour),
        rec("220", "Yossi Cohen", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED_ELSEWHERE, 76 * hour),
        rec("215", "Reception", CallRecord.Direction.INCOMING, CallRecord.Outcome.ANSWERED, 100 * hour, 64),
        rec("211", "Accounting", CallRecord.Direction.OUTGOING, CallRecord.Outcome.ANSWERED, 124 * hour, 312),
    )
}

@Preview(name = "Store 1 keypad", device = PHONE, showSystemUi = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun StoreKeypad() = Dark {
    MainTabs(AppTab.KEYPAD, unseenMissed = 1, onTab = {}) { KeypadScreen(online, Modifier.padding(it), initialNumber = "215") }
}

@Preview(name = "Store 2 incoming", device = PHONE, showSystemUi = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun StoreIncoming() = Dark { CallScreen(SipState(phase = CallPhase.INCOMING, remoteParty = "Dana Levi"), answer = {}) }

@Preview(name = "Store 3 in a call", device = PHONE, showSystemUi = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun StoreInCall() = Dark {
    CallScreen(
        SipState(phase = CallPhase.ACTIVE, remoteParty = "Reception", connectedAt = SystemClock.elapsedRealtime() - 83_000,
            audioRoutes = listOf(AudioRoute.PHONE, AudioRoute.SPEAKER, AudioRoute.BLUETOOTH), audioRoute = AudioRoute.BLUETOOTH),
        answer = {},
    )
}

@Preview(name = "Store 4 recents", device = PHONE, showSystemUi = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun StoreRecents() = Dark {
    MainTabs(AppTab.RECENTS, unseenMissed = 0, onTab = {}) {
        RecentsScreen(storeRecents(), canCall = true, onCall = {}, onDelete = {}, onClear = {}, modifier = Modifier.padding(it))
    }
}

@Preview(name = "Store 5 account", device = PHONE, showSystemUi = true, uiMode = Configuration.UI_MODE_NIGHT_YES)
@Composable
fun StoreAccount() = Dark {
    MainTabs(AppTab.ACCOUNT, unseenMissed = 0, onTab = {}) { AccountScreen(online, demoAccount, Modifier.padding(it)) }
}
