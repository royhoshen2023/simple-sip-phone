package com.royhoshen2023.sipphone.history

import android.annotation.SuppressLint
import android.content.Context
import androidx.core.content.edit
import com.royhoshen2023.sipphone.notify.MissedCalls
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.io.File
import java.util.concurrent.Executors

/**
 * The app's call history, saved to a file so it survives restarts: newest first, at most 500 calls, as the
 * iPhone app's CallHistory. Used on the main thread; the file is written on a background thread.
 */
// It keeps the application's context, which lives as long as the app: nothing to leak.
@SuppressLint("StaticFieldLeak")
object CallHistory {
    private lateinit var context: Context
    private lateinit var file: File
    private val writer = Executors.newSingleThreadExecutor()
    private var started = false

    private val _records = MutableStateFlow<List<CallRecord>>(emptyList())
    val records: StateFlow<List<CallRecord>> = _records.asStateFlow()

    /** Missed calls newer than the last time Recents was opened, for the tab's badge. */
    private val _unseenMissed = MutableStateFlow(0)
    val unseenMissed: StateFlow<Int> = _unseenMissed.asStateFlow()

    private const val PREFS = "recents"
    private const val SEEN = "missedSeenAt"

    fun start(appContext: Context) {
        if (started) return
        started = true
        context = appContext.applicationContext
        file = File(context.filesDir, "call-history.json")
        _records.value = if (file.exists()) CallRecord.listFromJson(file.readText()) else emptyList()
        countUnseen()
    }

    fun add(record: CallRecord) {
        if (!started) return
        val updated = CallRecord.insert(_records.value, record)
        if (updated === _records.value) return
        _records.value = updated
        save()
        countUnseen()
        if (record.isMissed) MissedCalls.notify(context, record, _unseenMissed.value)
    }

    fun delete(id: String) {
        _records.value = _records.value.filterNot { it.id == id }
        save()
        countUnseen()
    }

    fun clear() {
        _records.value = emptyList()
        save()
        countUnseen()
    }

    /** Recents is on screen: its missed calls are seen, and their notifications go. */
    fun markMissedSeen() {
        if (!started) return
        prefs().edit { putLong(SEEN, System.currentTimeMillis()) }
        _unseenMissed.value = 0
        MissedCalls.cancelAll(context)
    }

    private fun countUnseen() {
        val seenAt = prefs().getLong(SEEN, 0)
        _unseenMissed.value = _records.value.count { it.isMissed && it.date > seenAt }
    }

    private fun prefs() = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    private fun save() {
        val text = CallRecord.listToJson(_records.value)
        val target = file
        writer.execute {
            val temp = File(target.parentFile, target.name + ".tmp")
            temp.writeText(text)
            if (!temp.renameTo(target)) target.writeText(text)
        }
    }
}
