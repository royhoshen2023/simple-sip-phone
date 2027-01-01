package com.royhoshen2023.sipphone.telecom

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.media.AudioAttributes
import android.media.AudioManager
import android.media.Ringtone
import android.media.RingtoneManager
import android.os.Build
import android.os.IBinder
import android.os.SystemClock
import android.os.VibrationAttributes
import android.os.VibrationEffect
import android.os.Vibrator
import android.os.VibratorManager
import android.provider.Settings
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.app.Person
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import com.royhoshen2023.sipphone.CallActivity
import com.royhoshen2023.sipphone.R
import com.royhoshen2023.sipphone.sip.AppLog
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.SipManager
import com.royhoshen2023.sipphone.sip.SipState
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * Runs while there's a call: Android keeps the app, its network and its microphone going only for a
 * foreground service, which must show a notification. The notification is the call's: Answer and
 * Decline while it rings (full screen on a locked phone), Hang up during it. It also rings and vibrates,
 * from the push on when a push announced the call.
 */
class CallService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var watching: Job? = null
    private var vibrator: Vibrator? = null
    private var ringtone: Ringtone? = null
    private var startedAgainForMicrophone = false

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // Android requires startForeground soon after startForegroundService, even if the call already ended.
        goForeground(CallNotifications.build(this, SipManager.state.value))
        if (watching == null) {
            watching = scope.launch {
                SipManager.state
                    .map { Shown(it.phase, it.remoteParty, it.isOnHold, it.isHeldByRemote, it.connectedAt, it.isConnecting) }
                    .distinctUntilChanged()
                    .collect { show(it) }
            }
        }
        return START_NOT_STICKY
    }

    /** What the notification shows, so it changes only when one of these does. */
    private data class Shown(
        val phase: CallPhase, val remote: String, val held: Boolean, val heldByRemote: Boolean, val connectedAt: Long?,
        val connecting: Boolean,
    )

    private fun show(shown: Shown) {
        if (shown.phase == CallPhase.IDLE) {
            stopRinging()
            stopVibrating()
            ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
            stopSelf()
            return
        }
        if (shown.phase == CallPhase.INCOMING && !shown.connecting) {
            startRinging()
            startVibrating()
        } else {
            stopRinging()
            stopVibrating()
        }
        val notification = CallNotifications.build(this, SipManager.state.value)
        if (!startedAgainForMicrophone && (shown.phase == CallPhase.ACTIVE || shown.connecting)) {
            // Android lets the microphone work with the app off screen only if the service started while the
            // app was on it. A ringing call starts it in the background (from a push, or the INVITE), so once
            // the call is answered, most likely on the call screen, start it again.
            startedAgainForMicrophone = true
            goForeground(notification)
        } else {
            CallNotifications.post(this, notification)
        }
    }

    private fun goForeground(notification: Notification) {
        val microphone = ContextCompat.checkSelfPermission(this, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        val types = ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL or
            (if (microphone) ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE else 0)
        try {
            ServiceCompat.startForeground(this, CallNotifications.ID, notification, types)
        } catch (e: Exception) {
            // The microphone type can't start while the app is in the background: the call type alone, then.
            AppLog.log("SipPhone: call service with microphone refused ($e), starting without")
            try {
                ServiceCompat.startForeground(this, CallNotifications.ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL)
            } catch (e2: Exception) {
                AppLog.log("SipPhone: call service refused: $e2")
                CallNotifications.post(this, notification)
            }
        }
    }

    /**
     * The phone's ringtone, as its own calls ring: not in vibrate or silent mode, nor under Do Not Disturb
     * unless it lets calls from anyone through.
     */
    private fun startRinging() {
        if (ringtone != null) return
        val audio = getSystemService(AudioManager::class.java)
        if (audio.ringerMode != AudioManager.RINGER_MODE_NORMAL || !doNotDisturbAllowsCalls()) return
        try {
            val r = RingtoneManager.getRingtone(this, Settings.System.DEFAULT_RINGTONE_URI) ?: return
            r.audioAttributes = AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                .build()
            r.isLooping = true
            r.play()
            ringtone = r
        } catch (e: Exception) {
            AppLog.log("SipPhone: couldn't play the ringtone: $e")
        }
    }

    private fun doNotDisturbAllowsCalls(): Boolean {
        val manager = getSystemService(NotificationManager::class.java)
        return when (manager.currentInterruptionFilter) {
            NotificationManager.INTERRUPTION_FILTER_ALL, NotificationManager.INTERRUPTION_FILTER_UNKNOWN -> true
            NotificationManager.INTERRUPTION_FILTER_PRIORITY -> try {
                // Callers from anyone: the app's callers aren't the phone's contacts, so only then.
                val policy = manager.notificationPolicy
                policy.priorityCategories and NotificationManager.Policy.PRIORITY_CATEGORY_CALLS != 0 &&
                    policy.priorityCallSenders == NotificationManager.Policy.PRIORITY_SENDERS_ANY
            } catch (e: Exception) {
                false
            }
            else -> false
        }
    }

    private fun stopRinging() {
        ringtone?.stop()
        ringtone = null
    }

    /** As the phone vibrates for calls: not when it's silenced, and Android leaves it out under Do Not Disturb. */
    private fun startVibrating() {
        if (vibrator != null) return
        val audio = getSystemService(AudioManager::class.java)
        if (audio.ringerMode == AudioManager.RINGER_MODE_SILENT) return
        if (Build.VERSION.SDK_INT < 33 && audio.ringerMode == AudioManager.RINGER_MODE_NORMAL &&
            Settings.System.getInt(contentResolver, "vibrate_when_ringing", 1) == 0) return
        val v = if (Build.VERSION.SDK_INT >= 31) getSystemService(VibratorManager::class.java).defaultVibrator
            else @Suppress("DEPRECATION") getSystemService(Vibrator::class.java)
        if (!v.hasVibrator()) return
        val pattern = VibrationEffect.createWaveform(longArrayOf(0, 1000, 1000), 0)
        if (Build.VERSION.SDK_INT >= 33) {
            v.vibrate(pattern, VibrationAttributes.createForUsage(VibrationAttributes.USAGE_RINGTONE))
        } else {
            @Suppress("DEPRECATION")
            v.vibrate(pattern, AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE).build())
        }
        vibrator = v
    }

    private fun stopVibrating() {
        vibrator?.cancel()
        vibrator = null
    }

    override fun onDestroy() {
        stopRinging()
        stopVibrating()
        scope.cancel()
        super.onDestroy()
    }

    companion object {
        fun start(context: Context) {
            try {
                ContextCompat.startForegroundService(context, Intent(context, CallService::class.java))
            } catch (e: Exception) {
                // Android may not let a service start while the app is in the background: show the call anyway.
                AppLog.log("SipPhone: couldn't start the call service: $e")
                CallNotifications.post(context, CallNotifications.build(context, SipManager.state.value))
            }
        }
    }
}

/** The call notification and its channels. */
object CallNotifications {
    const val ID = 1
    private const val INCOMING = "calls_incoming"
    private const val ONGOING = "calls_ongoing"

    fun createChannels(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java)
        // No sound or vibration from the notification: the call service rings with the phone's ringtone and vibrates.
        manager.createNotificationChannel(
            NotificationChannel(INCOMING, "Incoming calls", NotificationManager.IMPORTANCE_HIGH).apply {
                setSound(null, null)
                enableVibration(false)
                lockscreenVisibility = Notification.VISIBILITY_PUBLIC
            }
        )
        manager.createNotificationChannel(
            NotificationChannel(ONGOING, "Ongoing calls", NotificationManager.IMPORTANCE_DEFAULT).apply {
                setSound(null, null)
                enableVibration(false)
            }
        )
    }

    fun build(context: Context, state: SipState): Notification {
        val person = Person.Builder().setName(state.remoteParty.ifEmpty { "Unknown" }).setImportant(true).build()
        val open = PendingIntent.getActivity(
            context, 0, Intent(context, CallActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val ringing = state.phase == CallPhase.INCOMING && !state.isConnecting
        val builder = NotificationCompat.Builder(context, if (ringing) INCOMING else ONGOING)
            .setSmallIcon(R.drawable.ic_stat_call)
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setOngoing(true)
            .setContentIntent(open)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
        if (ringing) {
            // Answer opens the call screen and answers there: the app is then on screen, which Android
            // needs before it lets the app use the microphone.
            val answer = PendingIntent.getActivity(
                context, 1,
                Intent(context, CallActivity::class.java).setAction(CallActivity.ACTION_ANSWER).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            builder.setStyle(NotificationCompat.CallStyle.forIncomingCall(person, action(context, CallActionReceiver.ACTION_DECLINE), answer))
                .setFullScreenIntent(open, true)
                .setContentText("Incoming call")
        } else {
            builder.setStyle(NotificationCompat.CallStyle.forOngoingCall(person, action(context, CallActionReceiver.ACTION_HANG_UP)))
                .setOnlyAlertOnce(true)
                .setContentText(
                    when {
                        state.isConnecting -> "Connecting…"
                        state.phase == CallPhase.OUTGOING -> "Calling…"
                        state.phase == CallPhase.ENDED -> "Call ended"
                        state.isOnHold -> "On hold"
                        state.isHeldByRemote -> "On hold by ${state.remoteParty}"
                        else -> "Ongoing call"
                    }
                )
            state.connectedAt?.let {
                builder.setUsesChronometer(true).setShowWhen(true)
                    .setWhen(System.currentTimeMillis() - (SystemClock.elapsedRealtime() - it))
            }
        }
        return builder.build()
    }

    private fun action(context: Context, action: String) = PendingIntent.getBroadcast(
        context, action.hashCode(), Intent(context, CallActionReceiver::class.java).setAction(action),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    fun post(context: Context, notification: Notification) {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED &&
            Build.VERSION.SDK_INT >= 33) return
        try {
            NotificationManagerCompat.from(context).notify(ID, notification)
        } catch (e: Exception) {
            AppLog.log("SipPhone: couldn't show the call notification: $e")
        }
    }

    fun cancel(context: Context) = NotificationManagerCompat.from(context).cancel(ID)
}

/** Decline and Hang up in the call notification. */
class CallActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (intent.action) {
            ACTION_DECLINE, ACTION_HANG_UP -> SipManager.hangUp()
        }
    }

    companion object {
        const val ACTION_DECLINE = "com.royhoshen2023.sipphone.DECLINE"
        const val ACTION_HANG_UP = "com.royhoshen2023.sipphone.HANG_UP"
    }
}
