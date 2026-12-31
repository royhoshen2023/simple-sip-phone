package com.royhoshen2023.sipphone.sip

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class AccountRulesTest {
    private val account = AccountSettings(username = "201", domain = "sip.example.com:5070", password = "pw")

    @Test fun dialing() {
        assertEquals("sip:203@sip.example.com:5070", dialTarget(" 203 ", account))
        assertEquals("sip:100@192.168.1.50", dialTarget("sip:100@192.168.1.50", account))
        assertEquals("sip:100@192.168.1.50", dialTarget("100@192.168.1.50", account))
        assertEquals("sip:192.168.1.50", dialTarget("192.168.1.50", account))
        assertNull(dialTarget("", account))
        assertNull(dialTarget("203", AccountSettings()))
    }

    /** The same hash as the iPhone app's RejectedPassword: SHA-256 of "user\ndomain\npassword", names lowercased. */
    @Test fun rejectedPasswordFingerprint() {
        // printf '201\nsip.example.com:5070\npw' | sha256sum
        assertEquals("c7005c50bdec3e2dc9fc9eb37a6d744c48521343d452e35ace0d6641e2efc426", RejectedPassword.fingerprint(account))
        assertEquals(RejectedPassword.fingerprint(account), RejectedPassword.fingerprint(account.copy(domain = "SIP.example.com:5070")))
    }

    @Test fun trimmed() {
        assertEquals(AccountSettings("201", "pbx", SipTransport.TCP, " pw "), AccountSettings(" 201 ", " pbx\n", SipTransport.TCP, " pw ").trimmed())
    }
}
