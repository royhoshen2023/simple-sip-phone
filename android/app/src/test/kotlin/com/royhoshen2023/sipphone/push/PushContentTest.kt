package com.royhoshen2023.sipphone.push

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec

class PushContentTest {
    /**
     * Made by the MikoPBX module's own PushSender::seal('test-password', caller 203, callerName Dana Levi,
     * extension 201, type call, callId 1735689600.42, sentAt 1735689600), so the app reads what the PBX sends.
     */
    private val fromModule = "rYPgk/5Qsl5cWWXM0tFFAfgV3sB4XTSXPNKNdpP0Dx+GQZJo918MFF1jV01mAgamiGjIdYoNgM+FzuPL6HsNkFK1K9yiwzqmNgWefy4igkj0pE21tjPvM8POX6x/oqIDK/2R4uBi1BuujwylStpnmrthdmBDNie48EuOA4/DOy15N/dKeRPkNlNyr1u64Elksk8="
    private val sentAt = 1735689600L
    private val call = mapOf("v" to "1", "type" to "call", "callId" to "1735689600.42", "enc" to fromModule)

    private fun dropped(result: PushContent.Result, reason: String) {
        assertTrue("expected dropped ($reason), got $result", result is PushContent.Dropped && reason in result.why)
    }

    @Test fun readsTheModulesBox() {
        val result = PushContent.read(call, "test-password", sentAt + 3)
        assertEquals(PushContent.Read(PushContent("call", "1735689600.42", "203", "Dana Levi")), result)
    }

    @Test fun anotherPasswordDoesNotOpenIt() = dropped(PushContent.read(call, "test-passwore", sentAt), "doesn't decrypt")

    @Test fun noPassword() = dropped(PushContent.read(call, "", sentAt), "no SIP password")

    @Test fun notEncrypted() = dropped(PushContent.read(call - "enc" + ("caller" to "203"), "test-password", sentAt), "isn't encrypted")

    @Test fun changedOnTheWay() {
        val box = Base64.getDecoder().decode(fromModule)
        box[20] = (box[20].toInt() xor 1).toByte()
        dropped(PushContent.read(call + ("enc" to Base64.getEncoder().encodeToString(box)), "test-password", sentAt), "doesn't decrypt")
        dropped(PushContent.read(call + ("enc" to "not base64!"), "test-password", sentAt), "doesn't decrypt")
        dropped(PushContent.read(call + ("enc" to "AAAA"), "test-password", sentAt), "doesn't decrypt")
    }

    @Test fun sendTimeFarFromThePhonesClock() {
        assertTrue(PushContent.read(call, "test-password", sentAt + 10 * 60) is PushContent.Read)
        // Sent 11 minutes before the phone's "now": the PBX's clock is behind.
        dropped(PushContent.read(call, "test-password", sentAt + 11 * 60), "11 min behind")
        dropped(PushContent.read(call, "test-password", sentAt - 11 * 60), "11 min ahead of")
    }

    @Test fun theRelayCantChangeTypeOrCallId() {
        dropped(PushContent.read(call + ("type" to "cancel"), "test-password", sentAt), "doesn't match")
        dropped(PushContent.read(call + ("callId" to "1735689600.43"), "test-password", sentAt), "doesn't match")
        dropped(PushContent.read(call - "callId", "test-password", sentAt), "doesn't match")
    }

    @Test fun aCancelAndAMissingName() {
        val enc = seal("pw", """{"type":"cancel","callId":"c1","caller":"203","callerName":"","sentAt":$sentAt}""")
        assertEquals(PushContent.Read(PushContent("cancel", "c1", "203", "203")),
            PushContent.read(mapOf("type" to "cancel", "callId" to "c1", "enc" to enc), "pw", sentAt))
        val unknown = seal("pw", """{"type":"call","callId":"c2","caller":null,"sentAt":$sentAt}""")
        assertEquals(PushContent.Read(PushContent("call", "c2", "Unknown", "Unknown")),
            PushContent.read(mapOf("type" to "call", "callId" to "c2", "enc" to unknown), "pw", sentAt))
    }

    @Test fun onlyCallsAndCancels() {
        val enc = seal("pw", """{"type":"message","callId":"c3","caller":"203","sentAt":$sentAt}""")
        dropped(PushContent.read(mapOf("type" to "message", "callId" to "c3", "enc" to enc), "pw", sentAt), "doesn't match")
    }

    /** As PushSender::seal does. */
    private fun seal(password: String, json: String): String {
        val nonce = ByteArray(12).also { SecureRandom().nextBytes(it) }
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, SecretKeySpec(PushContent.key(password), "AES"), GCMParameterSpec(128, nonce))
        return Base64.getEncoder().encodeToString(nonce + cipher.doFinal(json.toByteArray()))
    }
}
