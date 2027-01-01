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

    /** The call in Android's call system (the app has one at a time). */
    private var current: TelecomCall? = null

    /**
     * A call has started ringing or dialing: add it to Android's call system, then start the call service
     * (Android's guide: add the call, then startForeground, which the call system allows from the background).
     * The INVITE of a call a push already showed joins that call instead.
     */
    fun add(call: Call, displayName: String) {
        current?.takeIf { it.call == null && call.dir == Call.Dir.Incoming }?.let {
            it.attach(call)
            return
        }
        add(TelecomCall(call), displayName, Uri.parse(call.remoteAddress.asStringUriOnly()), call.dir == Call.Dir.Incoming)
    }

    /** A push says a call is coming: ring now, before its INVITE arrives (see SipManager.handlePush). */
    fun addPushed(displayName: String, number: String) {
        add(TelecomCall(null), displayName, Uri.fromParts("sip", number, null), incoming = true)
    }

    /** The pushed call ended before its INVITE arrived: declined here, or missed. */
    fun endPushed(declined: Boolean) {
        current?.takeIf { it.call == null }?.endWithoutInvite(declined)
    }

    private fun add(entry: TelecomCall, displayName: String, address: Uri, incoming: Boolean) {
        if (!isEnabled) {
            CallService.start(context)
            return
        }
        current = entry
        entry.onFinished = { if (current === entry) current = null }
        val attributes = CallAttributesCompat(
            displayName,
            address,
            if (incoming) CallAttributesCompat.DIRECTION_INCOMING else CallAttributesCompat.DIRECTION_OUTGOING,
            CallAttributesCompat.CALL_TYPE_AUDIO_CALL,
            CallAttributesCompat.SUPPORTS_SET_INACTIVE,
        )
        scope.launch {
            var added = false
            try {
                callsManager.addCall(
                    attributes,
                    { _ ->
                        onMain {
                            val call = entry.call
                            when {
                                // Answered on a watch or in the car before the INVITE: answered when it comes.
                                call == null -> if (SipManager.answerPushed()) entry.answered = true else error("the call is over")
                                !SipManager.answerFromSystem(call) -> error("the call isn't ringing")
                            }
                        }
                    },
                    { _ -> onMain { entry.call?.let { SipManager.endFromSystem(it) } ?: SipManager.declinePushed() } },
                    { onMain { entry.call?.takeIf { SipManager.setOnHold(false, it) } ?: error("the call can't be resumed now") } },
                    { onMain { entry.call?.takeIf { SipManager.setOnHold(true, it) } ?: error("the call can't be held now") } },
                ) {
                    added = true
                    // linphone's objects belong to the main thread.
                    val control = this
                    launch(Dispatchers.Main.immediate) {
                        CallService.start(context)
                        entry.added(control)
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                AppLog.log("SipPhone: Android's call system didn't take the call: $e")
                if (current === entry) current = null
                // The call still shows in the app and its notification; it's never declined for this.
                if (!added) CallService.start(context)
            }
        }
    }

    private suspend fun onMain(block: () -> Unit) = withContext(Dispatchers.Main.immediate) { block() }
}

/**
 * One call in Android's call system: tells it what linphone's call does. A call shown from a push has no
 * linphone call until its INVITE arrives ([attach]).
 */
private class TelecomCall(var call: Call?) {
    /** Android's call system has the call. */
    private var control: CallControlScope? = null
    /** Answered, as Android's call system knows. */
    var answered = false
    var onFinished: () -> Unit = {}
    private var finished = false
    private var mutedBySystem = false
    /** Ended before Android's call system had it: the cause to give it once it does. */
    private var endedEarly: Int? = null

    private val listener = object : CallListenerStub() {
        override fun onStateChanged(call: Call, state: Call.State, message: String) = follow(state)
    }

    fun added(control: CallControlScope) {
        this.control = control
        // Muted from a car or headset: follow it, and unmute only what was muted that way (as Linphone does).
        control.isMuted.onEach { muted ->
            withContext(Dispatchers.Main.immediate) {
                if (muted || mutedBySystem) {
                    mutedBySystem = muted
                    SipManager.setMuted(muted)
                }
            }
        }.launchIn(control)
        endedEarly?.let { disconnect(it); return }
        call?.let { follow(it) }
    }

    /** The INVITE for the call a push showed. */
    fun attach(call: Call) {
        this.call = call
        if (control != null) follow(call)
    }

    private fun follow(call: Call) {
        call.addListener(listener)
        follow(call.state)
    }

    /** No INVITE came for the pushed call: the caller hung up, it timed out, or it was declined here. */
    fun endWithoutInvite(declined: Boolean) {
        val cause = when {
            declined -> DisconnectCause.REJECTED
            answered -> DisconnectCause.REMOTE   // answered on a watch or in the car, and the caller hung up
            else -> DisconnectCause.MISSED
        }
        if (control == null) {
            endedEarly = cause
            finished = true
            onFinished()
        } else {
            disconnect(cause)
        }
    }

    private fun follow(state: Call.State) {
        when (state) {
            Call.State.Connected, Call.State.StreamsRunning -> if (!answered) {
                answered = true
                val incoming = call?.dir == Call.Dir.Incoming
                act("answer") { if (incoming) answer(CallAttributesCompat.CALL_TYPE_AUDIO_CALL) else setActive() }
            }
            Call.State.Pausing -> act("hold") { setInactive() }
            Call.State.Resuming -> act("resume") { setActive() }
            Call.State.End, Call.State.Error, Call.State.Released -> finish()
            else -> {}
        }
    }

    private fun finish() {
        val call = call ?: return
        if (finished) return
        call.removeListener(listener)
        // Android accepts only these four causes from a calling app.
        val endedHere = SipManager.wasEndedHere(call)
        disconnect(when {
            call.dir == Call.Dir.Incoming && !answered -> if (endedHere) DisconnectCause.REJECTED else DisconnectCause.MISSED
            endedHere -> DisconnectCause.LOCAL
            else -> DisconnectCause.REMOTE
        })
    }

    private fun disconnect(cause: Int) {
        finished = true
        onFinished()
        act("end") { disconnect(DisconnectCause(cause)) }
    }

    private fun act(what: String, request: suspend CallControlScope.() -> CallControlResult) {
        val control = control ?: return
        control.launch {
            try {
                val result = control.request()
                if (result is CallControlResult.Error) AppLog.log("SipPhone: Android's call system couldn't $what the call: $result")
            } catch (e: Exception) {
                AppLog.log("SipPhone: Android's call system couldn't $what the call: $e")
            }
        }
    }
}
