package com.royhoshen2023.sipphone.sip

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** The links the module makes (Lib/SetupLink.php: rawurlencode of each value) and the website's setup page button. */
class SetupLinkTest {
    @Test fun moduleLink() {
        // SetupLink::make for extension 201, server sip.example.com, TCP, name "Dana Levi", password "a&b#c+d e%f"
        val link = SetupLink.parse(
            "https://www.simplesipphone.app/setup/#v=1&s=sip.example.com&u=201&p=a%26b%23c%2Bd%20e%25f&t=tcp&n=Dana%20Levi"
        )!!
        assertEquals("sip.example.com", link.server)
        assertEquals("201", link.username)
        assertEquals("a&b#c+d e%f", link.password)
        assertEquals(SipTransport.TCP, link.transport)
        assertEquals("Dana Levi", link.name)
    }

    @Test fun setupPageButton() {
        val link = SetupLink.parse("simplesipphone://setup#v=1&s=192.168.4.30%3A5070&u=203&p=x")!!
        assertEquals("192.168.4.30:5070", link.server)
        assertEquals("203", link.username)
        assertEquals(SipTransport.UDP, link.transport)
        assertEquals("", link.name)
    }

    @Test fun withoutPassword() {
        val link = SetupLink.parse("https://www.simplesipphone.app/setup#s=pbx.example.org&u=204")!!
        assertEquals("", link.password)
    }

    @Test fun plusStaysPlusAndUtf8Decodes() {
        val link = SetupLink.parse("https://WWW.SimpleSipPhone.app/setup/#s=PBX.example.org&u=201&p=a+b&n=%D7%A9%D7%9C%D7%95%D7%9D")!!
        assertEquals("a+b", link.password)
        assertEquals("שלום", link.name)
        assertEquals("pbx.example.org", link.server)
    }

    @Test fun badPercentLeavesTheValueOut() {
        // A password that isn't percent-encoded properly is left out, as on the iPhone (removingPercentEncoding is nil).
        assertEquals("", SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&p=100%")!!.password)
        assertEquals("", SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&p=%zz")!!.password)
        assertEquals("", SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&p=%FF")!!.password)
        assertEquals("", SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&p=%+1")!!.password)
    }

    @Test fun notSetupLinks() {
        assertNull(SetupLink.parse("https://www.simplesipphone.app/support/#s=pbx&u=201"))
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setupx/#s=pbx&u=201"))
        assertNull(SetupLink.parse("http://www.simplesipphone.app/setup/#s=pbx&u=201"))
        assertNull(SetupLink.parse("https://evil.example/setup/#s=pbx&u=201"))
        assertNull(SetupLink.parse("simplesipphone://other#s=pbx&u=201"))
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/"))
    }

    @Test fun unusableDetails() {
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=20%201"))          // space in the user
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201%40evil"))      // @ in the user
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx%3A70000&u=201"))     // port too big
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx%3A0&u=201"))         // port 0
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=-pbx&u=201"))
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#u=201"))
        assertNull(SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx"))
    }

    @Test fun nameIsTrimmedAndShortened() {
        val long = "x".repeat(80)
        assertEquals(64, SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&n=$long")!!.name.length)
        assertEquals("Reception", SetupLink.parse("https://www.simplesipphone.app/setup/#s=pbx&u=201&n=%20Reception%20")!!.name)
    }
}
