package com.royhoshen2023.sipphone.pbx

import org.json.JSONArray
import org.json.JSONObject

/**
 * Live state of an extension, from the PBX's SIP presence (the same "BLF" status desk phones show). As the
 * iPhone app's ExtensionPresence (PresenceManager.swift).
 */
sealed interface ExtensionPresence {
    /** Subscribed, no NOTIFY yet. */
    data object Waiting : ExtensionPresence
    /** Registered and idle ("Ready"). */
    data object Available : ExtensionPresence
    data object Ringing : ExtensionPresence
    data object OnCall : ExtensionPresence
    data object OnHold : ExtensionPresence
    /** Not registered ("Unavailable"). */
    data object Offline : ExtensionPresence
    /** The PBX answered 404: no such extension. */
    data object NotFound : ExtensionPresence
    data class Failed(val why: String) : ExtensionPresence
}

/** The colour an extension's status dot has, on the Extensions tab, the Keypad and in the car. */
enum class StatusTone { FREE, RINGING, BUSY, OFFLINE, PROBLEM, DO_NOT_DISTURB, UNKNOWN, DISABLED }

/** An extension on the PBX, shown on the Extensions tab (the iPhone app's WatchedExtension). */
data class WatchedExtension(
    val number: String,
    val name: String,
    /** Status in the PBX's list: Available / Unavailable / Disabled / Unknown. */
    val pbxStatus: String? = null,
    /** Do Not Disturb on, from the PBX's list (module 1.9.0+). */
    val dnd: Boolean? = null,
) {
    val isDisabled: Boolean get() = pbxStatus == "Disabled"

    /**
     * On Do Not Disturb: the PBX's list says so and the live status agrees (the PBX shows it as busy). Live
     * "free" wins: Do Not Disturb was turned off since the list was loaded.
     */
    fun isDoNotDisturb(live: ExtensionPresence?): Boolean =
        dnd == true && (live == null || live == ExtensionPresence.Waiting || live == ExtensionPresence.OnCall)

    /** Live SIP presence when we have it, otherwise the status from the PBX's list. */
    fun shownState(live: ExtensionPresence?): ExtensionPresence? {
        if (live != null && live != ExtensionPresence.Waiting) return live
        return when (pbxStatus) {
            "Available" -> ExtensionPresence.Available
            "Unavailable" -> ExtensionPresence.Offline
            else -> live
        }
    }

    /** The status line shown for the extension on the phone and in the car. */
    fun statusText(live: ExtensionPresence?): String {
        if (isDisabled) return "Disabled"
        if (isDoNotDisturb(live)) return "Do not disturb"
        return when (val state = shownState(live)) {
            null, ExtensionPresence.Waiting -> "Checking…"
            ExtensionPresence.Available -> "Free"
            ExtensionPresence.Ringing -> "Ringing"
            ExtensionPresence.OnCall -> "On a call"
            ExtensionPresence.OnHold -> "On hold"
            ExtensionPresence.Offline -> "Offline"
            ExtensionPresence.NotFound -> "Not reachable"
            is ExtensionPresence.Failed -> state.why
        }
    }

    fun tone(live: ExtensionPresence?): StatusTone {
        if (isDisabled) return StatusTone.DISABLED
        if (isDoNotDisturb(live)) return StatusTone.DO_NOT_DISTURB
        return when (shownState(live)) {
            ExtensionPresence.Available -> StatusTone.FREE
            ExtensionPresence.Ringing -> StatusTone.RINGING
            ExtensionPresence.OnCall, ExtensionPresence.OnHold -> StatusTone.BUSY
            ExtensionPresence.Offline -> StatusTone.OFFLINE
            ExtensionPresence.NotFound, is ExtensionPresence.Failed -> StatusTone.PROBLEM
            ExtensionPresence.Waiting, null -> StatusTone.UNKNOWN
        }
    }

    fun isBusy(live: ExtensionPresence?): Boolean = when (shownState(live)) {
        ExtensionPresence.OnCall, ExtensionPresence.Ringing, ExtensionPresence.OnHold -> true
        else -> false
    }

    companion object {
        /** The extension whose number is exactly what was typed on the Keypad ("203", not "20"), if any. */
        fun matching(list: List<WatchedExtension>, typed: String): WatchedExtension? {
            val number = typed.trim()
            if (number.isEmpty()) return null
            return list.firstOrNull { it.number == number }
        }

        /** "12 extensions · 5 free · 2 busy", over the Extensions tab's list. */
        fun summary(list: List<WatchedExtension>, live: Map<String, ExtensionPresence>): String {
            val free = list.count { it.shownState(live[it.number]) == ExtensionPresence.Available }
            val busy = list.count { it.isBusy(live[it.number]) }
            return "${list.size} extensions · $free free · $busy busy"
        }

        fun toJson(list: List<WatchedExtension>): String = JSONArray().apply {
            list.forEach { e ->
                put(JSONObject().put("number", e.number).put("name", e.name)
                    .put("pbxStatus", e.pbxStatus ?: JSONObject.NULL).put("dnd", e.dnd ?: JSONObject.NULL))
            }
        }.toString()

        fun fromJson(text: String?): List<WatchedExtension> = try {
            val a = JSONArray(text ?: return emptyList())
            (0 until a.length()).map { i ->
                val o = a.getJSONObject(i)
                WatchedExtension(
                    number = o.getString("number"),
                    name = o.optString("name", ""),
                    pbxStatus = if (o.isNull("pbxStatus")) null else o.optString("pbxStatus"),
                    dnd = if (!o.has("dnd") || o.isNull("dnd")) null else o.optBoolean("dnd"),
                )
            }
        } catch (_: Exception) {
            emptyList()
        }
    }
}

/**
 * Asterisk's PIDF bodies carry `<basic>open|closed</basic>` and a `<note>` of Ready / Ringing / On the phone
 * / On hold / Unavailable.
 */
fun parsePidf(xml: String): ExtensionPresence {
    fun firstMatch(pattern: String): String? =
        Regex(pattern, setOf(RegexOption.IGNORE_CASE, RegexOption.DOT_MATCHES_ALL)).find(xml)
            ?.groupValues?.getOrNull(1)?.trim()?.lowercase()

    val note = firstMatch("""<(?:\w+:)?note[^>]*>(.*?)</(?:\w+:)?note>""") ?: ""
    val basic = firstMatch("""<(?:\w+:)?basic[^>]*>(.*?)</(?:\w+:)?basic>""") ?: ""
    return when {
        "ring" in note -> ExtensionPresence.Ringing
        "hold" in note -> ExtensionPresence.OnHold
        "phone" in note || "busy" in note || "on-the-phone" in xml.lowercase() -> ExtensionPresence.OnCall
        "unavailable" in note || "offline" in note || basic == "closed" -> ExtensionPresence.Offline
        "ready" in note || basic == "open" -> ExtensionPresence.Available
        else -> ExtensionPresence.Waiting
    }
}
