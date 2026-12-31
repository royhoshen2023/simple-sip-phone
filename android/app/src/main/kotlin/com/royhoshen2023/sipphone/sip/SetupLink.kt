package com.royhoshen2023.sipphone.sip

import java.io.ByteArrayOutputStream
import java.net.URI
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException

/**
 * A setup link from the Simple Sip Phone module for MikoPBX (1.11.0 and later): it opens the app with an
 * extension's account filled in, and one tap on Set up registers it.
 *
 *     https://www.simplesipphone.app/setup/#v=1&s=<server>&u=<extension>&p=<SIP password>&t=udp|tcp&n=<name>
 *     simplesipphone://setup#v=1&s=...    (the button on the website's setup page, if the link didn't open the app)
 *
 * Every value is percent-encoded. The part after # never reaches a web server. The module makes the link in
 * mikopbx-module/ModuleSipPhonePush/Lib/SetupLink.php, the website's setup page reads it in
 * website/assets/setup.js, and the iPhone app in SipPhone/SIP/SetupLink.swift; keep the four in step.
 */
data class SetupLink(
    val server: String,        // host[:port], as AccountSettings.domain
    val username: String,      // the extension
    val password: String,      // empty if the link has none: the user types it
    val transport: SipTransport,
    val name: String,          // the extension's name on the PBX, or ""
) {
    companion object {
        const val WEB_HOST = "www.simplesipphone.app"
        const val SCHEME = "simplesipphone"

        private val serverPattern = Regex("^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$")
        private val usernamePattern = Regex("^[A-Za-z0-9._-]{1,40}$")

        /** The link's account, or null if the text isn't a setup link or its details aren't usable. */
        fun parse(url: String): SetupLink? {
            val hash = url.indexOf('#')
            if (hash < 0) return null
            val base = try { URI(url.substring(0, hash)) } catch (_: Exception) { return null }
            val scheme = base.scheme?.lowercase()
            val host = base.host?.lowercase()
            val path = base.path.orEmpty()
            val onWebsite = scheme == "https" && host == WEB_HOST && (path == "/setup" || path.startsWith("/setup/"))
            val fromSetupPage = scheme == SCHEME && host == "setup"
            if (!onWebsite && !fromSetupPage) return null

            val values = HashMap<String, String>()
            for (pair in url.substring(hash + 1).split('&')) {
                val equals = pair.indexOf('=')
                if (equals <= 0) continue
                val value = percentDecode(pair.substring(equals + 1)) ?: continue
                values[pair.substring(0, equals)] = value
            }
            val server = values["s"]?.let(::validServer) ?: return null
            val username = values["u"]?.let(::validUsername) ?: return null
            return SetupLink(
                server = server,
                username = username,
                password = values["p"] ?: "",
                transport = if (values["t"]?.lowercase() == "tcp") SipTransport.TCP else SipTransport.UDP,
                name = (values["n"] ?: "").trim().take(64),
            )
        }

        /**
         * A host name or IPv4 address, with an optional port from 1 to 65535: the same rule as the module's
         * SetupLink::normalizeServer. Lowercased.
         */
        fun validServer(text: String): String? {
            val server = text.trim().lowercase()
            if (!serverPattern.matches(server)) return null
            val colon = server.indexOf(':')
            if (colon >= 0) {
                val port = server.substring(colon + 1).toIntOrNull() ?: return null
                if (port !in 1..65535) return null
            }
            return server
        }

        /** An extension or SIP user name: letters, digits, ".", "_" and "-", so it can't change the SIP address. */
        fun validUsername(text: String): String? {
            val username = text.trim()
            return if (usernamePattern.matches(username)) username else null
        }

        /** %XX decoding into UTF-8 text, as the iPhone app's removingPercentEncoding: "+" stays "+", bad input is null. */
        internal fun percentDecode(text: String): String? {
            if ('%' !in text) return text
            val bytes = ByteArrayOutputStream()
            var i = 0
            while (i < text.length) {
                if (text[i] == '%') {
                    if (i + 3 > text.length) return null
                    val high = hexValue(text[i + 1])
                    val low = hexValue(text[i + 2])
                    if (high < 0 || low < 0) return null
                    bytes.write(high * 16 + low)
                    i += 3
                } else {
                    val next = text.indexOf('%', i).let { if (it < 0) text.length else it }
                    bytes.write(text.substring(i, next).toByteArray(Charsets.UTF_8))
                    i = next
                }
            }
            return try {
                Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes.toByteArray())).toString()
            } catch (_: CharacterCodingException) {
                null
            }
        }

        private fun hexValue(c: Char): Int = when (c) {
            in '0'..'9' -> c - '0'
            in 'a'..'f' -> c - 'a' + 10
            in 'A'..'F' -> c - 'A' + 10
            else -> -1
        }
    }
}
