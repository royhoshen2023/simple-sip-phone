package com.royhoshen2023.sipphone.push

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.google.firebase.FirebaseApp
import com.google.firebase.messaging.FirebaseMessaging
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.royhoshen2023.sipphone.BuildConfig
import com.royhoshen2023.sipphone.sip.AppLog
import com.royhoshen2023.sipphone.sip.SipManager
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * Firebase Cloud Messaging: the MikoPBX module wakes the app with a push through the SipPhone relay when
 * its extension is called, also after the app was closed (swiped away), as Apple's VoIP pushes wake the
 * iPhone app. Android starts the app for it, and SipManager shows the call while the PBX waits for the
 * app to register again before it dials.
 */
class PushService : FirebaseMessagingService() {
    override fun onNewToken(token: String) {
        onMain { SipManager.setPushToken(token) }
    }

    override fun onMessageReceived(message: RemoteMessage) {
        AppLog.log("SipPhone: push received (${message.data["type"] ?: "no type"}, " +
            "${priority(message.priority)} priority, sent as ${priority(message.originalPriority)})")
        onMain { SipManager.handlePush(message.data) }
    }

    override fun onDeletedMessages() {
        AppLog.log("SipPhone: Firebase dropped pushes that waited too long")
    }

    /**
     * linphone lives on the main thread, and Firebase calls this on its own. Waits until it's done, while
     * Firebase still keeps the phone awake for the push.
     */
    private fun onMain(block: () -> Unit) {
        val done = CountDownLatch(1)
        Handler(Looper.getMainLooper()).post {
            try { block() } finally { done.countDown() }
        }
        done.await(5, TimeUnit.SECONDS)
    }

    private fun priority(value: Int) = when (value) {
        RemoteMessage.PRIORITY_HIGH -> "high"
        RemoteMessage.PRIORITY_NORMAL -> "normal"
        else -> "unknown"
    }

    companion object {
        /** The Firebase project this build's pushes come from, or "" if it was built without google-services.json. */
        val project: String = BuildConfig.PUSH_PROJECT

        /**
         * Asks Firebase for this phone's push token (it's kept, and onNewToken says when it changes).
         * [result] gets the token, or null if this phone can't get one, e.g. without Google Play services.
         */
        fun requestToken(context: Context, result: (String?) -> Unit) {
            if (project.isEmpty() || FirebaseApp.getApps(context).isEmpty()) {
                result(null)
                return
            }
            try {
                FirebaseMessaging.getInstance().token.addOnCompleteListener { task ->
                    if (task.isSuccessful) {
                        result(task.result)
                    } else {
                        AppLog.log("SipPhone: no push token from Firebase: ${task.exception}")
                        result(null)
                    }
                }
            } catch (e: Exception) {
                AppLog.log("SipPhone: no push token from Firebase: $e")
                result(null)
            }
        }
    }
}
