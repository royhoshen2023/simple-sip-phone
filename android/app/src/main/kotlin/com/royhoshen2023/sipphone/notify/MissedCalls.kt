package com.royhoshen2023.sipphone.notify

import com.royhoshen2023.sipphone.pbx.Presence
import android.Manifest
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import com.royhoshen2023.sipphone.MainActivity
import com.royhoshen2023.sipphone.R
import com.royhoshen2023.sipphone.history.CallRecord

/**
 * Missed-call notifications, as the iPhone app's MissedCallNotifier: one per missed call, with a Call back
 * button; tapping one opens Recents. The launcher shows a dot or count from them. Opening Recents clears them.
 */
object MissedCalls {
    private const val CHANNEL = "calls_missed"
    private const val GROUP = "missed_calls"
    private const val SUMMARY_ID = 2

    /** Intent extras MainActivity reads (see MainActivity.openNotification). */
    const val EXTRA_OPEN_RECENTS = "com.royhoshen2023.sipphone.OPEN_RECENTS"
    const val EXTRA_CALL_BACK = "com.royhoshen2023.sipphone.CALL_BACK"
    const val EXTRA_NOTIFICATION_ID = "com.royhoshen2023.sipphone.NOTIFICATION_ID"

    fun createChannel(context: Context) {
        context.getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, "Missed calls", NotificationManager.IMPORTANCE_DEFAULT)
        )
    }

    fun notify(context: Context, record: CallRecord, unseen: Int) {
        if (ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) return
        val id = notificationId(record)
        val name = record.displayName(Presence::name)
        val open = PendingIntent.getActivity(
            context, id * 2,
            Intent(context, MainActivity::class.java).putExtra(EXTRA_OPEN_RECENTS, true),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val callBack = PendingIntent.getActivity(
            context, id * 2 + 1,
            Intent(context, MainActivity::class.java)
                .putExtra(EXTRA_CALL_BACK, record.number)
                .putExtra(EXTRA_NOTIFICATION_ID, id),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val notification = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_call)
            .setContentTitle(name.ifEmpty { record.number })
            .setContentText(if (name.isEmpty()) "Missed call" else "Missed call · ${record.number}")
            .setCategory(NotificationCompat.CATEGORY_MISSED_CALL)
            .setWhen(record.date)
            .setShowWhen(true)
            .setNumber(unseen)
            .setAutoCancel(true)
            .setContentIntent(open)
            .addAction(R.drawable.ic_stat_call, "Call back", callBack)
            .setGroup(GROUP)
            .build()
        val summary = NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_call)
            .setContentTitle(if (unseen == 1) "1 missed call" else "$unseen missed calls")
            .setCategory(NotificationCompat.CATEGORY_MISSED_CALL)
            .setGroup(GROUP)
            .setGroupSummary(true)
            .setAutoCancel(true)
            .setContentIntent(open)
            .build()
        val manager = NotificationManagerCompat.from(context)
        manager.notify(id, notification)
        manager.notify(SUMMARY_ID, summary)
    }

    fun cancel(context: Context, id: Int) {
        NotificationManagerCompat.from(context).cancel(id)
    }

    fun cancelAll(context: Context) {
        val manager = context.getSystemService(NotificationManager::class.java)
        manager.activeNotifications.filter { it.notification.group == GROUP }.forEach { manager.cancel(it.id) }
    }

    /** Stable per call and clear of the call notification's id (1) and the summary's (2). */
    private fun notificationId(record: CallRecord) = 1000 + (record.id.hashCode() and 0x3fffffff) % 1_000_000
}
