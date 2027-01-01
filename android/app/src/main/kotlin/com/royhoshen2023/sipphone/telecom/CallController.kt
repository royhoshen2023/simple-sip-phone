package com.royhoshen2023.sipphone.telecom

import android.content.Context
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.telecom.DisconnectCause
import androidx.core.telecom.CallAttributesCompat
import androidx.core.telecom.CallControlResult
import androidx.core.telecom.CallControlScope
import androidx.core.telecom.CallsManager
import com.royhoshen2023.sipphone.sip.AppLog
import com.royhoshen2023.sipphone.sip.SipManager
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.launchIn
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.linphone.core.Call
import org.linphone.core.CallListenerStub

/**
 * Puts the app's calls into Android's call system (Jetpack Core-Telecom), as CallKit does on the iPhone:
 * Bluetooth headsets, watches and cars can answer and end them, a phone call can put them on hold, and
 * Android knows the app is in a call. linphone still plays the sound and picks the audio device; this
 * follows the calls' states, the same way Linphone's own Android app does.
 */
class CallController(private val context: Context) {
    private val callsManager = CallsManager(context)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    /** False on devices without Android's call system (some tablets): linphone then handles audio focus itself. */
    val isEnabled: Boolean = run {
        val pm = context.packageManager
        val feature = if (Build.VERSION.SDK_INT >= 33) PackageManager.FEATURE_TELECOM else PackageManager.FEATURE_CONNECTION_SERVICE
        if (!pm.hasSystemFeature(feature)) {
            AppLog.log("SipPhone: this device has no Android call system; calls show only in the app")
            false
        } else try {
            callsManager.registerAppWithTelecom(CallsManager.CAPABILITY_BASELINE)
            true
        } catch (e: Exception) {
            AppLog.log("SipPhone: couldn't register with Android's call system: $e")
            false
        }
    }

    /**
     * A call has started ringing or dialing: add it to Android's call system, then start the call service
     * (Android's guide: add the call, then startForeground, which the call system allows from the background).
     */
    fun add(call: Call, displayName: String) {
        if (!isEnabled) {
            CallService.start(context)
            return
        }
        val attributes = CallAttributesCompat(
            displayName,
            Uri.parse(call.remoteAddress.asStringUriOnly()),
            if (call.dir == Call.Dir.Incoming) CallAttributesCompat.DIRECTION_INCOMING else CallAttributesCompat.DIRECTION_OUTGOING,
            CallAttributesCompat.CALL_TYPE_AUDIO_CALL,
            CallAttributesCompat.SUPPORTS_SET_INACTIVE,
        )
        scope.launch {
            var added = false
            try {
                callsManager.addCall(
                    attributes,
                    { _ -> onMain { if (!SipManager.answerFromSystem(call)) error("the call isn't ringing") } },
                    { _ -> onMain { SipManager.endFromSystem(call) } },
                    { onMain { if (!SipManager.setOnHold(false, call)) error("the call can't be resumed now") } },
                    { onMain { if (!SipManager.setOnHold(true, call)) error("the call can't be held now") } },
                ) {
                    added = true
                    // linphone's objects belong to the main thread.
                    val control = this
                    launch(Dispatchers.Main.immediate) {
                        CallService.start(context)
                        TelecomCall(call, control).start()
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                AppLog.log("SipPhone: Android's call system didn't take the call: $e")
                // The call still shows in the app and its notification; it's never declined for this.
                if (!added) CallService.start(context)
            }
        }
    }

    private suspend fun onMain(block: () -> Unit) = withContext(Dispatchers.Main.immediate) { block() }
}

/** One call in Android's call system: tells it what linphone's call does. */
private class TelecomCall(private val call: Call, private val control: CallControlScope) {
    private var answered = false
    private var finished = false
    private var mutedBySystem = false

    private val listener = object : CallListenerStub() {
        override fun onStateChanged(call: Call, state: Call.State, message: String) = follow(state)
    }

    fun start() {
        call.addListener(listener)
        follow(call.state)
        // Muted from a car or headset: follow it, and unmute only what was muted that way (as Linphone does).
        control.isMuted.onEach { muted ->
            withContext(Dispatchers.Main.immediate) {
                if (muted || mutedBySystem) {
                    mutedBySystem = muted
                    SipManager.setMuted(muted)
                }
            }
        }.launchIn(control)
    }

    private fun follow(state: Call.State) {
        when (state) {
            Call.State.Connected, Call.State.StreamsRunning -> if (!answered) {
                answered = true
                act("answer") {
                    if (call.dir == Call.Dir.Incoming) control.answer(CallAttributesCompat.CALL_TYPE_AUDIO_CALL) else control.setActive()
                }
            }
            Call.State.Pausing -> act("hold") { control.setInactive() }
            Call.State.Resuming -> act("resume") { control.setActive() }
            Call.State.End, Call.State.Error, Call.State.Released -> finish()
            else -> {}
        }
    }

    private fun finish() {
        if (finished) return
        finished = true
        call.removeListener(listener)
        // Android accepts only these four causes from a calling app.
        val endedHere = SipManager.wasEndedHere(call)
        val cause = when {
            call.dir == Call.Dir.Incoming && !answered -> if (endedHere) DisconnectCause.REJECTED else DisconnectCause.MISSED
            endedHere -> DisconnectCause.LOCAL
            else -> DisconnectCause.REMOTE
        }
        act("end") { control.disconnect(DisconnectCause(cause)) }
    }

    private fun act(what: String, request: suspend () -> CallControlResult) {
        control.launch {
            try {
                val result = request()
                if (result is CallControlResult.Error) AppLog.log("SipPhone: Android's call system couldn't $what the call: $result")
            } catch (e: Exception) {
                AppLog.log("SipPhone: Android's call system couldn't $what the call: $e")
            }
        }
    }
}
