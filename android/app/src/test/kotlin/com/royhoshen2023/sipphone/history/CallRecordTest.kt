package com.royhoshen2023.sipphone.history

import com.royhoshen2023.sipphone.history.CallRecord.Direction.INCOMING
import com.royhoshen2023.sipphone.history.CallRecord.Direction.OUTGOING
import com.royhoshen2023.sipphone.history.CallRecord.EndStatus
import com.royhoshen2023.sipphone.history.CallRecord.Outcome
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDateTime
import java.time.ZoneId
import java.util.Locale

class CallRecordTest {
    private val zone = ZoneId.of("Asia/Jerusalem")
    /** Friday 1 January 2027, 15:00 there. */
    private val now = LocalDateTime.of(2027, 1, 1, 15, 0).atZone(zone).toInstant().toEpochMilli()

    private fun record(
        outcome: Outcome = Outcome.ANSWERED, direction: CallRecord.Direction = INCOMING, name: String = "",
        number: String = "203", callId: String = "", date: Long = now, duration: Int = 0,
    ) = CallRecord(callId = callId, number = number, name = name, direction = direction, outcome = outcome,
        date = date, duration = duration)

    private fun at(day: Int, hour: Int, minute: Int = 0, month: Int = 1, year: Int = 2027) =
        LocalDateTime.of(year, month, day, hour, minute).atZone(zone).toInstant().toEpochMilli()

    @Test fun outcomesAsOnTheIphone() {
        assertEquals(Outcome.ANSWERED, CallRecord.outcome(EndStatus.SUCCESS, incoming = true, busy = false, declinedHere = false))
        // Turned away as busy by the app (another call was going on): missed. Declined here, also as busy: declined.
        assertEquals(Outcome.MISSED, CallRecord.outcome(EndStatus.DECLINED, incoming = true, busy = true, declinedHere = false))
        assertEquals(Outcome.DECLINED, CallRecord.outcome(EndStatus.DECLINED, incoming = true, busy = true, declinedHere = true))
        assertEquals(Outcome.DECLINED, CallRecord.outcome(EndStatus.DECLINED, incoming = true, busy = false, declinedHere = false))
        assertEquals(Outcome.FAILED, CallRecord.outcome(EndStatus.DECLINED, incoming = false, busy = true, declinedHere = false))
        assertEquals(Outcome.MISSED, CallRecord.outcome(EndStatus.MISSED, incoming = true, busy = false, declinedHere = false))
        assertEquals(Outcome.MISSED, CallRecord.outcome(EndStatus.ABORTED, incoming = true, busy = false, declinedHere = false))
        assertEquals(Outcome.CANCELLED, CallRecord.outcome(EndStatus.ABORTED, incoming = false, busy = false, declinedHere = false))
        assertEquals(Outcome.ANSWERED_ELSEWHERE,
            CallRecord.outcome(EndStatus.ACCEPTED_ELSEWHERE, incoming = true, busy = false, declinedHere = false))
        assertEquals(Outcome.FAILED, CallRecord.outcome(EndStatus.OTHER, incoming = true, busy = false, declinedHere = false))
    }

    @Test fun missedIsOnlyIncoming() {
        assertTrue(record(Outcome.MISSED).isMissed)
        assertFalse(record(Outcome.MISSED, OUTGOING).isMissed)
        assertFalse(record(Outcome.DECLINED).isMissed)
    }

    @Test fun detailTexts() {
        assertEquals("1:05", record(duration = 65).detailText())
        assertEquals("203 · 1:05:09", record(name = "Dana Levi", duration = 3909).detailText())
        assertEquals("Missed", record(Outcome.MISSED).detailText())
        assertEquals("203 · Missed", record(Outcome.MISSED, name = "Dana Levi").detailText())
        // A name that is just the number isn't shown twice.
        assertEquals("Declined", record(Outcome.DECLINED, name = "203").detailText())
        assertEquals("No answer", record(Outcome.CANCELLED, OUTGOING).detailText())
        assertEquals("Answered elsewhere", record(Outcome.ANSWERED_ELSEWHERE).detailText())
    }

    @Test fun whenTexts() {
        // Newer Java (and Android) put a narrow no-break space before AM.
        assertEquals("9:30 AM", record(date = at(1, 9, 30)).whenText(now, zone, Locale.US).replace('\u202F', ' '))
        assertEquals("09:30", record(date = at(1, 9, 30)).whenText(now, zone, Locale.UK))
        assertEquals("Yesterday", record(date = at(31, 23, 59, month = 12, year = 2026)).whenText(now, zone, Locale.US))
        assertEquals("Monday", record(date = at(28, 8, month = 12, year = 2026)).whenText(now, zone, Locale.US))
        // A week ago is a date.
        assertEquals("12/25/26", record(date = at(25, 8, month = 12, year = 2026)).whenText(now, zone, Locale.US))
    }

    @Test fun jsonRoundTrip() {
        val records = listOf(record(Outcome.MISSED, name = "Dana Levi", callId = "a@b", duration = 0),
            record(Outcome.ANSWERED, OUTGOING, number = "sip:door@192.168.4.50", duration = 12))
        assertEquals(records, CallRecord.listFromJson(CallRecord.listToJson(records)))
        // Unreadable entries are dropped, and a broken file reads as empty.
        val withUnknown = CallRecord.listToJson(records).replace("\"ANSWERED\"", "\"RECORDED\"")
        assertEquals(1, CallRecord.listFromJson(withUnknown).size)
        assertEquals(emptyList<CallRecord>(), CallRecord.listFromJson("{not json"))
    }

    @Test fun insertNewestFirstDedupedAndCapped() {
        val first = record(callId = "one")
        val list = CallRecord.insert(emptyList(), first)
        val second = record(callId = "two")
        assertEquals(listOf(second, first), CallRecord.insert(list, second))
        // The same SIP call again is ignored; pushed calls without a Call-ID are always added.
        assertSame(list, CallRecord.insert(list, record(callId = "one")))
        assertEquals(2, CallRecord.insert(CallRecord.insert(emptyList(), record()), record()).size)
        var many = emptyList<CallRecord>()
        repeat(CallRecord.MAX_RECORDS + 5) { many = CallRecord.insert(many, record(callId = "c$it")) }
        assertEquals(CallRecord.MAX_RECORDS, many.size)
        assertEquals("c${CallRecord.MAX_RECORDS + 4}", many.first().callId)
    }
}
