package com.royhoshen2023.sipphone.pbx

import com.royhoshen2023.sipphone.pbx.ExtensionPresence.Available
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.Failed
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.NotFound
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.Offline
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.OnCall
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.OnHold
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.Ringing
import com.royhoshen2023.sipphone.pbx.ExtensionPresence.Waiting
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The same rules as the iPhone app's PresenceManager.swift and ExtensionsView.swift. */
class ExtensionStatusTest {
    /** A NOTIFY body as Asterisk's res_pjsip_pidf_body_generator builds it. */
    private fun pidf(basic: String, note: String, extra: String = "") = """<?xml version="1.0" encoding="UTF-8"?>
<presence entity="sip:201@pbx.example.com" xmlns="urn:ietf:params:xml:ns:pidf"
 xmlns:dm="urn:ietf:params:xml:ns:pidf:data-model" xmlns:rpid="urn:ietf:params:xml:ns:pidf:rpid">
 <note>$note</note>
 <tuple id="201"><status><basic>$basic</basic></status><contact priority="1">sip:201@pbx.example.com</contact></tuple>
 <dm:person>$extra</dm:person>
</presence>"""

    @Test fun readsAsterisksPresence() {
        assertEquals(Available, parsePidf(pidf("open", "Ready")))
        assertEquals(Ringing, parsePidf(pidf("open", "Ringing")))
        assertEquals(OnCall, parsePidf(pidf("open", "On the phone", "<rpid:activities><rpid:on-the-phone/></rpid:activities>")))
        assertEquals(OnHold, parsePidf(pidf("open", "On hold")))
        assertEquals(Offline, parsePidf(pidf("closed", "Unavailable")))
        assertEquals(Offline, parsePidf(pidf("closed", "")))
        assertEquals(OnCall, parsePidf(pidf("open", "", "<rpid:activities><rpid:on-the-phone/></rpid:activities>")))
        assertEquals(Available, parsePidf(pidf("open", "")))
        assertEquals(Waiting, parsePidf("<presence/>"))
        // Namespace prefixes and other letter cases, as other PBXs write them.
        assertEquals(Ringing, parsePidf("<p:presence><p:note>RINGING</p:note><p:basic>open</p:basic></p:presence>"))
    }

    private val free = WatchedExtension("201", "Dana Levi", "Available")
    private val away = WatchedExtension("202", "", "Unavailable")
    private val dnd = WatchedExtension("203", "Front desk", "Available", dnd = true)
    private val disabled = WatchedExtension("204", "Old phone", "Disabled")

    @Test fun statusTexts() {
        assertEquals("Free", free.statusText(null))          // from the PBX's list
        assertEquals("Free", free.statusText(Waiting))
        assertEquals("On a call", free.statusText(OnCall))   // live status wins
        assertEquals("Ringing", free.statusText(Ringing))
        assertEquals("On hold", free.statusText(OnHold))
        assertEquals("Offline", away.statusText(null))
        assertEquals("Not reachable", free.statusText(NotFound))
        assertEquals("Error 503", free.statusText(Failed("Error 503")))
        assertEquals("Checking…", WatchedExtension("205", "", "Unknown").statusText(null))
        assertEquals("Disabled", disabled.statusText(Available))
    }

    @Test fun doNotDisturbNeedsTheLiveStatusToAgree() {
        assertTrue(dnd.isDoNotDisturb(null))
        assertTrue(dnd.isDoNotDisturb(Waiting))
        assertTrue(dnd.isDoNotDisturb(OnCall))   // the PBX shows it as busy
        assertEquals("Do not disturb", dnd.statusText(OnCall))
        assertEquals(StatusTone.DO_NOT_DISTURB, dnd.tone(null))
        // Turned off since the list was loaded.
        assertFalse(dnd.isDoNotDisturb(Available))
        assertEquals("Free", dnd.statusText(Available))
        assertFalse(free.isDoNotDisturb(null))
    }

    @Test fun tones() {
        assertEquals(StatusTone.FREE, free.tone(null))
        assertEquals(StatusTone.RINGING, free.tone(Ringing))
        assertEquals(StatusTone.BUSY, free.tone(OnCall))
        assertEquals(StatusTone.BUSY, free.tone(OnHold))
        assertEquals(StatusTone.OFFLINE, away.tone(null))
        assertEquals(StatusTone.PROBLEM, free.tone(NotFound))
        assertEquals(StatusTone.PROBLEM, free.tone(Failed("No answer")))
        assertEquals(StatusTone.UNKNOWN, WatchedExtension("205", "").tone(Waiting))
        assertEquals(StatusTone.DISABLED, disabled.tone(OnCall))
    }

    @Test fun summaryAndMatching() {
        val list = listOf(free, away, dnd, disabled)
        assertEquals("4 extensions · 1 free · 1 busy", WatchedExtension.summary(list, mapOf("203" to OnCall)))
        assertEquals(free, WatchedExtension.matching(list, " 201 "))
        assertNull(WatchedExtension.matching(list, "20"))   // the exact number only
        assertNull(WatchedExtension.matching(list, ""))
    }

    @Test fun savedListRoundTrips() {
        val list = listOf(free, away, dnd)
        assertEquals(list, WatchedExtension.fromJson(WatchedExtension.toJson(list)))
        assertEquals(emptyList<WatchedExtension>(), WatchedExtension.fromJson(null))
        assertEquals(emptyList<WatchedExtension>(), WatchedExtension.fromJson("not json"))
    }
}
