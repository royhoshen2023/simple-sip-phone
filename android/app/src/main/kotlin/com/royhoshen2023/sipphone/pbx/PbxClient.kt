package com.royhoshen2023.sipphone.pbx

import android.annotation.SuppressLint
import com.royhoshen2023.sipphone.sip.AccountSettings
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.URL
import java.net.URLEncoder
import java.security.KeyStore
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Base64
import javax.net.ssl.HostnameVerifier
import javax.net.ssl.HttpsURLConnection
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLException
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/** Why a call to the Simple Sip Phone module failed, in the words the screens show (as the iPhone app's DirectoryError). */
open class PbxError(message: String) : Exception(message) {
    class NotConfigured : PbxError("Set up your SIP account first.")
    class ModuleMissing : PbxError(
        "Install the Simple Sip Phone module on MikoPBX to see all extensions: in the PBX web interface, go to " +
            "Modules, upload ModuleSipPhonePush.zip and enable it."
    )
    class Unauthorized : PbxError("The PBX rejected your extension or SIP password.")
    class Http(val code: Int) : PbxError("The PBX returned HTTP $code.")
    class BadResponse : PbxError("Unexpected answer from the PBX.")
    class CertificateChanged : PbxError(
        "The PBX's certificate changed. If your administrator replaced it, choose Save & register on the Account tab."
    )
}

/** One extension from the PBX's list (ModuleSipPhonePush: GET /pbxcore/api/sipphone/extensions). */
data class DirectoryEntry(
    val number: String,
    val name: String,
    /** Available / Unavailable / Disabled / Unknown */
    val status: String,
    /** Do Not Disturb on (module 1.9.0+); null from older modules. */
    val dnd: Boolean?,
)

/** What the client remembers between launches: the web address that answered, and the PBX's certificates. */
interface PbxMemory {
    var workingBase: String?
    /** The SHA-256 of the public key of the certificate first seen at [base], for one the phone doesn't trust by itself. */
    fun certificate(base: String): String?
    fun rememberCertificate(base: String, pin: String)
    /** Signed out, or Save & register: forget the address and the certificates. */
    fun forget()
}

/** The body of an answer and its HTTP status. */
class PbxAnswer(val status: Int, val body: ByteArray, val contentType: String?) {
    val text: String get() = String(body, Charsets.UTF_8)
}

/**
 * Talks to MikoPBX's web interface with the account's own SIP credentials (no API key), for the Simple Sip
 * Phone module's app calls: the extension list, Do Not Disturb and recordings. Mirrors the iPhone app's
 * ExtensionDirectoryClient (ExtensionDirectory.swift); keep the two in step.
 *
 * MikoPBX's certificate is normally self-signed. A certificate the phone trusts is used as usual. Any other
 * is remembered the first time, per address, and a different one is refused afterwards: only for the PBX's
 * own host, and only until the user saves the account again (see [PbxMemory.forget]).
 *
 * Blocking: call it from a background thread (the screens use Dispatchers.IO).
 */
class PbxClient(
    private val memory: PbxMemory,
    /** Whether the PBX rejected these credentials: then nothing is sent, as each try is another failed sign-in. */
    private val isRejected: (AccountSettings) -> Boolean,
    /** The ports tried for the web interface: 443 (MikoPBX's default), then 4443. */
    private val ports: List<Int> = WEB_PORTS,
    private val systemTrust: X509TrustManager = defaultTrustManager(),
) {
    /** Where to look for the PBX web interface, in order: https://<SIP host>, then https://<SIP host>:4443. */
    fun candidates(settings: AccountSettings): List<String> {
        val host = settings.host.trim()
        if (host.isEmpty()) return emptyList()
        return ports.map { if (it == 443) "https://$host" else "https://$host:$it" }
    }

    /**
     * Tries each possible PBX web address (the one that worked last time first) until one answers with the
     * extension list. A wrong password stops the search: that address is the PBX.
     */
    fun fetchExtensions(settings: AccountSettings): List<DirectoryEntry> {
        if (!settings.isComplete) throw PbxError.NotConfigured()
        if (isRejected(settings)) throw PbxError.Unauthorized()
        val candidates = candidates(settings).toMutableList()
        if (candidates.isEmpty()) throw PbxError.NotConfigured()
        memory.workingBase?.let { saved ->
            if (candidates.remove(saved)) candidates.add(0, saved)
        }
        var firstPbxError: Exception? = null   // an answer from something that looked like the PBX
        var lastError: Exception = PbxError.NotConfigured()
        for (base in candidates) {
            try {
                val entries = fetchExtensions(base, settings)
                memory.workingBase = base
                return entries
            } catch (e: PbxError.Unauthorized) {
                throw e
            } catch (e: Exception) {
                log("SipPhone: extension list not at $base: $e")
                if (firstPbxError == null && e is PbxError) firstPbxError = e
                lastError = e
            }
        }
        throw firstPbxError ?: lastError
    }

    private fun fetchExtensions(base: String, settings: AccountSettings): List<DirectoryEntry> {
        val answer = request(base, "extensions", emptyMap(), settings, "GET", null, EXTENSIONS_TIMEOUT)
        when (answer.status) {
            200 -> {}
            401, 403 -> throw PbxError.Unauthorized()
            404 -> throw PbxError.ModuleMissing()
            else -> throw PbxError.Http(answer.status)
        }
        // Without the module, MikoPBX answers this address with its own page or error JSON.
        return parseExtensions(answer.text) ?: run {
            log("SipPhone: unexpected extension list reply from $base: ${answer.text.take(300)}")
            throw PbxError.ModuleMissing()
        }
    }

    // region Other module calls

    /** The PBX web address that answered last; finds it first (by loading the extension list) if needed. */
    private fun workingBase(settings: AccountSettings): String {
        if (!settings.isComplete) throw PbxError.NotConfigured()
        val candidates = candidates(settings)
        memory.workingBase?.takeIf { it in candidates }?.let { return it }
        fetchExtensions(settings)
        return memory.workingBase?.takeIf { it in candidates } ?: throw PbxError.NotConfigured()
    }

    /** GET /pbxcore/api/sipphone/<path>. */
    fun get(path: String, settings: AccountSettings, query: Map<String, String> = emptyMap()): PbxAnswer {
        if (isRejected(settings)) throw PbxError.Unauthorized()
        return request(workingBase(settings), path, query, settings, "GET", null, MODULE_TIMEOUT)
    }

    /** POST /pbxcore/api/sipphone/<path> with a JSON body. */
    fun post(path: String, json: JSONObject, settings: AccountSettings): PbxAnswer {
        if (isRejected(settings)) throw PbxError.Unauthorized()
        return request(workingBase(settings), path, emptyMap(), settings, "POST", json.toString().toByteArray(), MODULE_TIMEOUT)
    }

    /**
     * Downloads /pbxcore/api/sipphone/<path> into [target] when the PBX answers 200: the status and the MIME
     * type. A long timeout: the PBX may convert the recording first.
     */
    fun download(path: String, settings: AccountSettings, query: Map<String, String>, target: File): Pair<Int, String?> {
        if (isRejected(settings)) throw PbxError.Unauthorized()
        val connection = open(workingBase(settings), path, query, settings, "GET", DOWNLOAD_TIMEOUT)
        try {
            val status = connection.responseCode
            if (status == 200) {
                connection.inputStream.use { input -> target.outputStream().use { input.copyTo(it) } }
            }
            return status to connection.contentType?.substringBefore(';')?.trim()
        } catch (e: SSLException) {
            throw certificateError(e)
        } finally {
            connection.disconnect()
        }
    }

    // endregion

    // region Requests

    private fun request(
        base: String, path: String, query: Map<String, String>, settings: AccountSettings,
        method: String, body: ByteArray?, timeout: Int,
    ): PbxAnswer {
        val connection = open(base, path, query, settings, method, timeout)
        try {
            connection.setRequestProperty("Accept", "application/json")
            if (body != null) {
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/json")
                connection.outputStream.use { it.write(body) }
            }
            val status = connection.responseCode
            val stream = if (status >= 400) connection.errorStream else connection.inputStream
            val bytes = stream?.use { it.readBytes() } ?: ByteArray(0)
            return PbxAnswer(status, bytes, connection.contentType)
        } catch (e: SSLException) {
            throw certificateError(e)
        } finally {
            connection.disconnect()
        }
    }

    private fun open(
        base: String, path: String, query: Map<String, String>, settings: AccountSettings, method: String, timeout: Int,
    ): HttpsURLConnection {
        val q = query.entries.joinToString("&") { "${enc(it.key)}=${enc(it.value)}" }
        val url = URL("$base/pbxcore/api/sipphone/$path" + if (q.isEmpty()) "" else "?$q")
        val connection = url.openConnection() as? HttpsURLConnection ?: throw IOException("not an HTTPS address: $url")
        val trust = PbxTrust(base, memory, systemTrust)
        connection.sslSocketFactory = SSLContext.getInstance("TLS").apply { init(null, arrayOf(trust), null) }.socketFactory
        connection.hostnameVerifier = trust.hostnameVerifier
        connection.instanceFollowRedirects = false
        connection.useCaches = false
        connection.connectTimeout = timeout
        connection.readTimeout = timeout
        connection.requestMethod = method
        val credentials = Base64.getEncoder().encodeToString("${settings.username}:${settings.password}".toByteArray(Charsets.UTF_8))
        connection.setRequestProperty("Authorization", "Basic $credentials")
        connection.setRequestProperty("User-Agent", "SipPhone (Android)")
        return connection
    }

    /** A refused certificate says so; other TLS failures keep their own message. */
    private fun certificateError(e: SSLException): Exception =
        if (generateSequence<Throwable>(e) { it.cause }.any { it is CertificateChangedException }) PbxError.CertificateChanged() else e

    // endregion

    companion object {
        val WEB_PORTS = listOf(443, 4443)
        private const val EXTENSIONS_TIMEOUT = 8_000
        private const val MODULE_TIMEOUT = 15_000
        private const val DOWNLOAD_TIMEOUT = 90_000

        /** Written to the app's log; tests leave it quiet. */
        var log: (String) -> Unit = {}

        private fun enc(s: String) = URLEncoder.encode(s, "UTF-8")

        /** The module's answer: {"result": true, "data": [{number, name, status, dnd}, …]}; null for anything else. */
        fun parseExtensions(text: String): List<DirectoryEntry>? = try {
            val o = JSONObject(text)
            if (!o.optBoolean("result", false)) null else {
                val data = o.getJSONArray("data")
                (0 until data.length()).map { i ->
                    val e = data.getJSONObject(i)
                    DirectoryEntry(
                        number = e.get("number").toString(),
                        name = e.optString("name", ""),
                        status = e.optString("status", "Unknown"),
                        dnd = if (e.has("dnd") && !e.isNull("dnd")) e.optBoolean("dnd") else null,
                    )
                }
            }
        } catch (_: Exception) {
            null
        }

        fun defaultTrustManager(): X509TrustManager {
            val factory = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm())
            factory.init(null as KeyStore?)
            return factory.trustManagers.filterIsInstance<X509TrustManager>().first()
        }

        /** What's remembered of a certificate: the SHA-256 of its public key, in hex. */
        fun pin(certificate: X509Certificate): String =
            MessageDigest.getInstance("SHA-256").digest(certificate.publicKey.encoded).joinToString("") { "%02x".format(it) }
    }
}

/** The certificate at an address isn't the one remembered for it. */
internal class CertificateChangedException : CertificateException("the PBX's certificate isn't the one it had before")

/**
 * Trust for one PBX web address. A certificate the phone trusts (from a public certificate authority, for the
 * name in the address) is accepted as usual. Otherwise the address's certificate is remembered the first time
 * and must stay the same: [checkServerTrusted] throws for any other.
 */
// Lint warns about any X509TrustManager of one's own. This one asks the phone's own first, and for a certificate
// it doesn't trust accepts only the one remembered for this address: it never turns checking off.
@SuppressLint("CustomX509TrustManager")
internal class PbxTrust(
    private val base: String,
    private val memory: PbxMemory,
    private val system: X509TrustManager,
) : X509TrustManager {
    override fun checkClientTrusted(chain: Array<out X509Certificate>?, authType: String?) =
        throw CertificateException("the app doesn't accept client certificates")

    override fun getAcceptedIssuers(): Array<X509Certificate> = system.acceptedIssuers

    override fun checkServerTrusted(chain: Array<out X509Certificate>?, authType: String?) {
        if (chain.isNullOrEmpty()) throw CertificateException("the PBX sent no certificate")
        try {
            system.checkServerTrusted(chain, authType)
            return
        } catch (_: Exception) {
            // Self-signed, as MikoPBX's own certificate is: the one remembered for this address, if any.
        }
        // An expired one too, as on the iPhone: PBXs keep their self-signed certificate for years.
        if (!acceptRemembered(chain[0])) throw CertificateChangedException()
    }

    /** A trusted certificate for another name (a PBX reached by its IP address) is held to the same rule. */
    val hostnameVerifier = HostnameVerifier { hostname, session ->
        if (HttpsURLConnection.getDefaultHostnameVerifier().verify(hostname, session)) return@HostnameVerifier true
        val certificate = session.peerCertificates.firstOrNull() as? X509Certificate ?: return@HostnameVerifier false
        acceptRemembered(certificate)
    }

    private fun acceptRemembered(certificate: X509Certificate): Boolean {
        val pin = PbxClient.pin(certificate)
        val known = memory.certificate(base)
        if (known == null) {
            memory.rememberCertificate(base, pin)
            PbxClient.log("SipPhone: remembering the certificate of $base (${pin.take(16)}…)")
            return true
        }
        if (known == pin) return true
        PbxClient.log("SipPhone: the certificate of $base changed (${pin.take(16)}…, was ${known.take(16)}…): refused")
        return false
    }
}
