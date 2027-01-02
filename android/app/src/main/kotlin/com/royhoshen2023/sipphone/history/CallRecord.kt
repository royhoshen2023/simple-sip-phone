package com.royhoshen2023.sipphone.history

import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.time.format.TextStyle
import java.util.Locale
import java.util.UUID

/** One finished call in the Recents tab, as the iPhone app's CallRecord (CallHistory.swift). */
data class CallRecord(
    val id: String = UUID.randomUUID().toString(),
    /** The SIP Call-ID, "" for a pushed call whose INVITE never came. */
    val callId: String,
    val number: String,
    val name: String,
    val direction: Direction,
    val outcome: Outcome,
    /** When the call started, in milliseconds since 1970. */
    val date: Long,
    /** Seconds talked, 0 when not answered. */
    val duration: Int,
) {
    enum class Direction { INCOMING, OUTGOING }
    enum class Outcome { ANSWERED, MISSED, DECLINED, CANCELLED, FAILED, ANSWERED_ELSEWHERE }
    /** How a call ended, as linphone's call log says (Call.Status), in the app's own terms. */
    enum class EndStatus { SUCCESS, DECLINED, MISSED, ABORTED, ACCEPTED_ELSEWHERE, OTHER }

    val isMissed: Boolean get() = direction == Direction.INCOMING && outcome == Outcome.MISSED

    /** The caller's name, or "" when the call carried none (or only the number). */
    val knownName: String get() = if (name.isNotEmpty() && name != number) name else ""

    /**
     * The name to show: the one the call carried, else the PBX's name for the number (from its extension
     * list, [pbxName]), else "" (as the iPhone app's CallRecord.knownName).
     */
    fun displayName(pbxName: (String) -> String): String = knownName.ifEmpty { pbxName(number).takeIf { it != number } ?: "" }

    /** "203 · Missed", "1:05", ... The number is included when a name ([name]) is shown above it. */
    fun detailText(name: String = knownName): String {
        val parts = mutableListOf<String>()
        if (name.isNotEmpty()) parts += number
        parts += when (outcome) {
            Outcome.ANSWERED -> durationText(duration)
            Outcome.MISSED -> "Missed"
            Outcome.DECLINED -> "Declined"
            Outcome.CANCELLED -> if (direction == Direction.OUTGOING) "No answer" else "Cancelled"
            Outcome.FAILED -> "Failed"
            Outcome.ANSWERED_ELSEWHERE -> "Answered elsewhere"
        }
        return parts.joinToString(" · ")
    }

    /** "12:30", "Yesterday", "Monday" or a date, like the phone's call history. */
    fun whenText(now: Long = System.currentTimeMillis(), zone: ZoneId = ZoneId.systemDefault(), locale: Locale = Locale.getDefault()): String {
        val start = Instant.ofEpochMilli(date).atZone(zone)
        val today = Instant.ofEpochMilli(now).atZone(zone).toLocalDate()
        val day = start.toLocalDate()
        return when {
            day == today -> start.format(DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(locale))
            day == today.minusDays(1) -> "Yesterday"
            day.isAfter(today.minusDays(7)) && !day.isAfter(today) ->
                start.dayOfWeek.getDisplayName(TextStyle.FULL, locale)
            else -> start.format(DateTimeFormatter.ofLocalizedDate(FormatStyle.SHORT).withLocale(locale))
        }
    }

    fun toJson(): JSONObject = JSONObject()
        .put("id", id).put("callId", callId).put("number", number).put("name", name)
        .put("direction", direction.name).put("outcome", outcome.name)
        .put("date", date).put("duration", duration)

    companion object {
        const val MAX_RECORDS = 500

        fun durationText(seconds: Int): String =
            if (seconds >= 3600) "%d:%02d:%02d".format(Locale.ROOT, seconds / 3600, seconds / 60 % 60, seconds % 60)
            else "%d:%02d".format(Locale.ROOT, seconds / 60, seconds % 60)

        /** Null for an entry this version can't read (a newer app's outcome, say), which is then dropped. */
        fun fromJson(o: JSONObject): CallRecord? = runCatching {
            CallRecord(
                id = o.getString("id"), callId = o.optString("callId"), number = o.getString("number"),
                name = o.optString("name"), direction = Direction.valueOf(o.getString("direction")),
                outcome = Outcome.valueOf(o.getString("outcome")), date = o.getLong("date"), duration = o.optInt("duration"),
            )
        }.getOrNull()

        fun listToJson(records: List<CallRecord>): String =
            JSONArray().apply { records.forEach { put(it.toJson()) } }.toString()

        fun listFromJson(text: String): List<CallRecord> = runCatching {
            val array = JSONArray(text)
            (0 until array.length()).mapNotNull { array.optJSONObject(it)?.let(::fromJson) }
        }.getOrDefault(emptyList())

        /** [record] first, unless a call with its Call-ID is already there; at most [MAX_RECORDS], newest first. */
        fun insert(records: List<CallRecord>, record: CallRecord): List<CallRecord> {
            if (record.callId.isNotEmpty() && records.any { it.callId == record.callId }) return records
            return (listOf(record) + records).take(MAX_RECORDS)
        }

        /**
         * The outcome shown for a finished call, as on the iPhone. A caller the app turned away as busy by
         * itself (another call was going on) counts as missed; one declined on this phone, also sent as
         * busy (486), as declined.
         */
        fun outcome(status: EndStatus, incoming: Boolean, busy: Boolean, declinedHere: Boolean): Outcome = when (status) {
            EndStatus.SUCCESS -> Outcome.ANSWERED
            EndStatus.DECLINED -> when {
                !incoming -> Outcome.FAILED
                busy && !declinedHere -> Outcome.MISSED
                else -> Outcome.DECLINED
            }
            EndStatus.ACCEPTED_ELSEWHERE -> Outcome.ANSWERED_ELSEWHERE
            EndStatus.MISSED, EndStatus.ABORTED -> if (incoming) Outcome.MISSED else Outcome.CANCELLED
            EndStatus.OTHER -> Outcome.FAILED
        }
    }
}
