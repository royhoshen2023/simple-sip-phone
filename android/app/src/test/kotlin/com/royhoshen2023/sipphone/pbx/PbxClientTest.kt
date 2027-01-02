package com.royhoshen2023.sipphone.pbx

import com.royhoshen2023.sipphone.sip.AccountSettings
import com.sun.net.httpserver.HttpExchange
import com.sun.net.httpserver.HttpsConfigurator
import com.sun.net.httpserver.HttpsServer
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import java.io.File
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.security.KeyStore
import java.security.cert.CertificateFactory
import java.util.Base64
import javax.net.ssl.KeyManagerFactory
import javax.net.ssl.SSLContext
import javax.net.ssl.TrustManagerFactory
import javax.net.ssl.X509TrustManager

/**
 * PbxClient against HTTPS servers on this machine standing in for MikoPBX's web interface. The test
 * certificates in resources/pbx (password "test") were made with openssl:
 * - self-a.p12, self-b.p12: self-signed, with different keys (a PBX before and after its certificate changed);
 * - ca.crt: a test certificate authority, standing in for one the phone trusts;
 * - ca-ip.p12: from it, for 127.0.0.1; ca-name.p12: from it, for pbx.example.com only.
 */
class PbxClientTest {
    private class FakePbx(certificate: String) {
        private var server: HttpsServer = start(certificate, 0)
        val port = server.address.port
        val requests = mutableListOf<String>()
        var authorization: String? = null
        var lastBody: String? = null
        /** The answer to each path: status, content type and body. */
        val answers = mutableMapOf<String, Triple<Int, String, ByteArray>>()

        private fun start(certificate: String, port: Int) = HttpsServer.create(InetSocketAddress("127.0.0.1", port), 0).apply {
            httpsConfigurator = HttpsConfigurator(serverContext(certificate))
            createContext("/") { exchange -> answer(exchange) }
            start()
        }

        /** The same address with another certificate, as a PBX whose certificate was replaced. */
        fun use(certificate: String) {
            server.stop(0)
            server = start(certificate, port)
        }

        fun answer(path: String, status: Int, body: String, type: String = "application/json") {
            answers[path] = Triple(status, type, body.toByteArray())
        }

        private fun answer(exchange: HttpExchange) {
            val path = exchange.requestURI.path.removePrefix("/pbxcore/api/sipphone/")
            synchronized(requests) { requests += "${exchange.requestMethod} $path${exchange.requestURI.query?.let { "?$it" } ?: ""}" }
            authorization = exchange.requestHeaders.getFirst("Authorization")
            lastBody = exchange.requestBody.readBytes().toString(Charsets.UTF_8)
            val (status, type, body) = answers[path] ?: Triple(404, "text/html", "<html>Not found</html>".toByteArray())
            exchange.responseHeaders.add("Content-Type", type)
            exchange.responseHeaders.add("Connection", "close")
            exchange.sendResponseHeaders(status, body.size.toLong())
            exchange.responseBody.use { it.write(body) }
        }

        fun stop() = server.stop(0)
    }

    private class Memory : PbxMemory {
        override var workingBase: String? = null
        val certificates = mutableMapOf<String, String>()
        override fun certificate(base: String) = certificates[base]
        override fun rememberCertificate(base: String, pin: String) { certificates[base] = pin }
        override fun forget() { workingBase = null; certificates.clear() }
    }

    private val servers = mutableListOf<FakePbx>()
    private val memory = Memory()
    private var rejected = false
    private val account = AccountSettings(username = "203", domain = "127.0.0.1", password = "s3cret:pass")

    private val list = """{"result":true,"data":[{"number":"201","name":"Dana Levi","status":"Available","dnd":false},""" +
        """{"number":202,"name":"","status":"Unavailable"},{"number":"203","name":"Front desk","status":"Available","dnd":true}]}"""

    @Before fun noKeepAlive() {
        System.setProperty("http.keepAlive", "false")
    }

    @After fun stopServers() = servers.forEach(FakePbx::stop)

    private fun pbx(certificate: String = "self-a") = FakePbx(certificate).also { servers += it }

    private fun client(ports: List<Int>, trust: X509TrustManager = trustNothing()) =
        PbxClient(memory, isRejected = { rejected }, ports = ports, systemTrust = trust)

    private fun base(port: Int) = "https://127.0.0.1:$port"

    @Test fun loadsTheListWithTheSipCredentials() {
        val pbx = pbx().apply { answer("extensions", 200, list) }
        val entries = client(listOf(pbx.port)).fetchExtensions(account)
        assertEquals(
            listOf(
                DirectoryEntry("201", "Dana Levi", "Available", false),
                DirectoryEntry("202", "", "Unavailable", null),
                DirectoryEntry("203", "Front desk", "Available", true),
            ),
            entries,
        )
        assertEquals("Basic " + Base64.getEncoder().encodeToString("203:s3cret:pass".toByteArray()), pbx.authorization)
        assertEquals(listOf("GET extensions"), pbx.requests)
        assertEquals(base(pbx.port), memory.workingBase)
    }

    @Test fun triesTheNextAddressAndThenStartsWithTheOneThatAnswered() {
        val other = pbx()   // not the module: MikoPBX's own page
        val module = pbx().apply { answer("extensions", 200, list) }
        val client = client(listOf(other.port, module.port))
        assertEquals(3, client.fetchExtensions(account).size)
        assertEquals(base(module.port), memory.workingBase)
        assertEquals(1, other.requests.size)
        client.fetchExtensions(account)
        assertEquals("the address that answered is tried first", 1, other.requests.size)
        assertEquals(2, module.requests.size)
    }

    @Test fun anAddressThatDoesntAnswerIsSkipped() {
        val closed = ServerSocket(0).use { it.localPort }
        val module = pbx().apply { answer("extensions", 200, list) }
        assertEquals(3, client(listOf(closed, module.port)).fetchExtensions(account).size)
    }

    @Test fun aWrongPasswordStopsTheSearch() {
        val first = pbx().apply { answer("extensions", 401, "") }
        val second = pbx().apply { answer("extensions", 200, list) }
        expect<PbxError.Unauthorized> { client(listOf(first.port, second.port)).fetchExtensions(account) }
        assertTrue(second.requests.isEmpty())
    }

    @Test fun withoutTheModule() {
        val page = pbx().apply { answer("extensions", 200, "<html><body>MikoPBX</body></html>", "text/html") }
        val error = pbx().apply { answer("extensions", 200, """{"result":false,"messages":{"error":["Unknown action"]}}""") }
        val missing = pbx()
        for (pbx in listOf(page, error, missing)) {
            expect<PbxError.ModuleMissing> { client(listOf(pbx.port)).fetchExtensions(account) }
        }
        val broken = pbx().apply { answer("extensions", 500, "") }
        val e = expect<PbxError.Http> { client(listOf(broken.port)).fetchExtensions(account) }
        assertEquals(500, e.code)
        assertEquals("The PBX returned HTTP 500.", e.message)
    }

    @Test fun nothingIsSentWhileThePasswordIsRejected() {
        val pbx = pbx().apply { answer("extensions", 200, list); answer("dnd", 200, """{"dnd":true}""") }
        rejected = true
        val client = client(listOf(pbx.port))
        expect<PbxError.Unauthorized> { client.fetchExtensions(account) }
        memory.workingBase = base(pbx.port)
        expect<PbxError.Unauthorized> { client.get("dnd", account) }
        assertTrue(pbx.requests.isEmpty())
    }

    @Test fun anIncompleteAccountSendsNothing() {
        expect<PbxError.NotConfigured> { client(listOf(1)).fetchExtensions(AccountSettings(username = "203")) }
    }

    @Test fun addressesTriedInOrder() {
        val client = PbxClient(memory, isRejected = { false })
        assertEquals(listOf("https://pbx.example.com", "https://pbx.example.com:4443"),
            client.candidates(account.copy(domain = "pbx.example.com:5060")))
        assertEquals(emptyList<String>(), client.candidates(account.copy(domain = "")))
    }

    // region Certificates

    @Test fun aSelfSignedCertificateIsRememberedAndMustStayTheSame() {
        val pbx = pbx("self-a").apply { answer("extensions", 200, list) }
        val client = client(listOf(pbx.port))
        client.fetchExtensions(account)
        val pin = memory.certificates[base(pbx.port)]
        assertNotNull("remembered the first time", pin)
        client.fetchExtensions(account)
        assertEquals(pin, memory.certificates[base(pbx.port)])

        pbx.use("self-b")
        val e = expect<PbxError.CertificateChanged> { client.fetchExtensions(account) }
        assertTrue(e.message!!.contains("Save & register"))
        assertEquals("nothing sent with the refused certificate", 2, pbx.requests.size)

        // Save & register forgets it: the new certificate is taken.
        memory.forget()
        assertEquals(3, client.fetchExtensions(account).size)
        assertTrue(memory.certificates[base(pbx.port)] != pin)
    }

    @Test fun aTrustedCertificateIsUsedAsUsual() {
        val pbx = pbx("ca-ip").apply { answer("extensions", 200, list) }
        client(listOf(pbx.port), trust = trustTestCa()).fetchExtensions(account)
        assertNull("nothing to remember", memory.certificates[base(pbx.port)])
    }

    @Test fun aTrustedCertificateForAnotherNameIsHeldToTheSameRule() {
        // A PBX reached by its IP address, with a certificate for its name.
        val pbx = pbx("ca-name").apply { answer("extensions", 200, list) }
        val client = client(listOf(pbx.port), trust = trustTestCa())
        client.fetchExtensions(account)
        assertNotNull(memory.certificates[base(pbx.port)])
        pbx.use("ca-ip")   // trusted and right for the address: fine whatever was remembered
        client.fetchExtensions(account)
        pbx.use("self-b")
        expect<PbxError.CertificateChanged> { client.fetchExtensions(account) }
    }

    @Test fun certificatesAreRememberedPerAddress() {
        val a = pbx("self-a")
        val b = pbx("self-b").apply { answer("extensions", 200, list) }
        client(listOf(a.port, b.port)).fetchExtensions(account)
        assertEquals(2, memory.certificates.size)
    }

    // endregion

    // region Other module calls

    @Test fun getPostAndDownloadUseTheAddressThatAnswered() {
        val other = pbx()
        val pbx = pbx().apply {
            answer("extensions", 200, list)
            answer("dnd", 200, """{"dnd":true}""")
            answer("recordings/play", 200, "ID3 fake mp3", "audio/mpeg")
        }
        val client = client(listOf(other.port, pbx.port))
        // The first call finds the address by loading the list.
        val dnd = client.post("dnd", JSONObject().put("on", true), account)
        assertEquals(200, dnd.status)
        assertEquals("""{"dnd":true}""", dnd.text)
        assertEquals("""{"on":true}""", pbx.lastBody)
        assertEquals(listOf("GET extensions", "POST dnd"), pbx.requests)

        assertEquals(404, client.get("recordings", account, mapOf("offset" to "0", "limit" to "50")).status)
        assertEquals("GET recordings?offset=0&limit=50", pbx.requests.last())

        val file = File.createTempFile("recording", ".part").apply { deleteOnExit() }
        val (status, type) = client.download("recordings/play", account, mapOf("id" to "42"), file)
        assertEquals(200, status)
        assertEquals("audio/mpeg", type)
        assertEquals("ID3 fake mp3", file.readText())
        assertEquals("GET recordings/play?id=42", pbx.requests.last())
        assertEquals(1, other.requests.size)
    }

    @Test fun aDownloadThatFailsLeavesTheFileAlone() {
        val pbx = pbx().apply { answer("extensions", 200, list) }
        memory.workingBase = base(pbx.port)
        val file = File.createTempFile("recording", ".part").apply { deleteOnExit() }
        val (status, _) = client(listOf(pbx.port)).download("recordings/play", account, mapOf("id" to "7"), file)
        assertEquals(404, status)
        assertEquals(0L, file.length())
    }

    // endregion

    @Test fun parsesOnlyTheModulesAnswer() {
        assertNull(PbxClient.parseExtensions("<html></html>"))
        assertNull(PbxClient.parseExtensions("""{"result":false}"""))
        assertEquals(emptyList<DirectoryEntry>(), PbxClient.parseExtensions("""{"result":true,"data":[]}"""))
    }

    private inline fun <reified T : Throwable> expect(block: () -> Unit): T {
        try {
            block()
        } catch (e: Throwable) {
            if (e is T) return e
            throw AssertionError("expected ${T::class.simpleName}, got $e", e)
        }
        fail("expected ${T::class.simpleName}")
        throw IllegalStateException()
    }

    private companion object {
        fun resource(name: String) = PbxClientTest::class.java.getResourceAsStream("/pbx/$name") ?: error("no test resource $name")

        fun serverContext(name: String): SSLContext {
            val keys = KeyStore.getInstance("PKCS12").apply { resource("$name.p12").use { load(it, "test".toCharArray()) } }
            val managers = KeyManagerFactory.getInstance(KeyManagerFactory.getDefaultAlgorithm()).apply { init(keys, "test".toCharArray()) }
            return SSLContext.getInstance("TLS").apply { init(managers.keyManagers, null, null) }
        }

        fun trustManager(store: KeyStore): X509TrustManager =
            TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm()).apply { init(store) }
                .trustManagers.filterIsInstance<X509TrustManager>().first()

        /** The phone's own trust, with no certificate authority that signed any test certificate. */
        fun trustNothing(): X509TrustManager = trustManager(KeyStore.getInstance(KeyStore.getDefaultType()).apply { load(null) })

        /** The phone's own trust, as if the test certificate authority were a public one. */
        fun trustTestCa(): X509TrustManager = trustManager(KeyStore.getInstance(KeyStore.getDefaultType()).apply {
            load(null)
            setCertificateEntry("ca", resource("ca.crt").use { CertificateFactory.getInstance("X.509").generateCertificate(it) })
        })
    }
}
