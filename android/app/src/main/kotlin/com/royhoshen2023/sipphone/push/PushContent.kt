package com.royhoshen2023.sipphone.push

import org.json.JSONException
import org.json.JSONObject
import java.security.GeneralSecurityException
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.Mac
import javax.crypto.spec.GCMParameterSpec
import javax.crypto.spec.SecretKeySpec
import kotlin.math.abs

/**
 * What a call push says, as the iPhone app reads it (PushContent in PushKitManager.swift; keep the two in
 * step). The MikoPBX module (PushSender::seal) encrypts the caller details, type, call id and send time
 * with AES-256-GCM, key = HKDF-SHA256 of this extension's SIP password with info "SipPhone push v1", so
 * the push relay, Firebase and Google can't read or forge them. The relay passes on
 * {"v": "1", "type": "call" or "cancel", "callId": "...", "enc": "<base64 box>"}.
 */
data class PushContent(val type: String, val callId: String, val caller: String, val callerName: String) {
    sealed interface Result
    data class Read(val push: PushContent) : Result
    /** Not from this phone's PBX, or not readable: [why] is for the log. */
    data class Dropped(val why: String) : Result

    companion object {
        /** How far the PBX's send time may be from the phone's clock. */
        const val MAX_CLOCK_DIFFERENCE = 10 * 60L

        /** [now] in seconds since 1970. */
        fun read(data: Map<String, String>, password: String, now: Long): Result {
            val outerType = data["type"]
            val outerId = data["callId"]
            // Android pushes always come through the relay, which only passes on encrypted ones.
            val enc = data["enc"] ?: return Dropped("it isn't encrypted")
            if (password.isEmpty()) return Dropped("no SIP password is saved to decrypt it")
            val fields = open(enc, password) ?: return Dropped("it doesn't decrypt with this phone's SIP password")
            val difference = fields.optLong("sentAt", 0) - now
            if (abs(difference) > MAX_CLOCK_DIFFERENCE) {
                val side = if (difference < 0) "behind" else "ahead of"
                return Dropped("its send time is ${abs(difference) / 60} min $side the phone's clock (check the PBX's time)")
            }
            // The relay passes type and call id in clear too; it must not be able to change them.
            val type = fields.text("type")
            val callId = fields.text("callId")
            if (type == null || type != outerType || (type != "call" && type != "cancel") || callId == null || callId != outerId) {
                return Dropped("its type or call id doesn't match the encrypted ones")
            }
            val caller = fields.text("caller") ?: "Unknown"
            return Read(PushContent(type, callId, caller, fields.text("callerName") ?: caller))
        }

        /** Opens nonce (12 bytes) || ciphertext || tag (16 bytes) and parses the JSON inside. */
        fun open(enc: String, password: String): JSONObject? = try {
            val box = Base64.getDecoder().decode(enc)
            if (box.size <= NONCE + TAG) null else {
                val cipher = Cipher.getInstance("AES/GCM/NoPadding")
                cipher.init(Cipher.DECRYPT_MODE, SecretKeySpec(key(password), "AES"), GCMParameterSpec(TAG * 8, box, 0, NONCE))
                JSONObject(String(cipher.doFinal(box, NONCE, box.size - NONCE), Charsets.UTF_8))
            }
        } catch (e: IllegalArgumentException) {
            null   // not base64
        } catch (e: GeneralSecurityException) {
            null   // another key, or changed on the way
        } catch (e: JSONException) {
            null
        }

        /** HKDF-SHA256 (RFC 5869) without salt, as PHP's hash_hkdf and CryptoKit's HKDF do: 32 bytes. */
        fun key(password: String): ByteArray {
            val mac = Mac.getInstance("HmacSHA256")
            mac.init(SecretKeySpec(ByteArray(32), "HmacSHA256"))
            val prk = mac.doFinal(password.toByteArray(Charsets.UTF_8))
            mac.init(SecretKeySpec(prk, "HmacSHA256"))
            mac.update(INFO.toByteArray(Charsets.UTF_8))
            mac.update(1)
            return mac.doFinal()
        }

        private fun JSONObject.text(name: String): String? = (opt(name) as? String)?.takeIf { it.isNotEmpty() }

        private const val INFO = "SipPhone push v1"
        private const val NONCE = 12
        private const val TAG = 16
    }
}
