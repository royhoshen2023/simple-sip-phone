package com.royhoshen2023.sipphone.sip

import android.util.Log
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/**
 * The app's log: Android's log (adb logcat -s SipPhone), and the last lines kept in memory for the
 * Account tab's Share log, so a problem can be looked at without a computer.
 */
object AppLog {
    private const val MAX_LINES = 4000
    private val lines = ArrayDeque<String>()
    private val time = SimpleDateFormat("HH:mm:ss.SSS", Locale.US)

    fun log(message: String) {
        Log.i("SipPhone", message)
        keep(message)
    }

    /** A line from linphone, already in Android's log. */
    fun keep(message: String) = synchronized(lines) {
        lines.addLast("${time.format(Date())} $message")
        while (lines.size > MAX_LINES) lines.removeFirst()
    }

    fun text(): String = synchronized(lines) { lines.joinToString("\n") }
}
