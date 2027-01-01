package com.royhoshen2023.sipphone.push

import org.junit.Assert.assertEquals
import org.junit.Test

class PushRegistrationTest {
    private val token = "dQw4w9WgXcQ:APA91bH-Kz_9xYq3LmN0pRsTuVwXyZaBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789abcdefGHIJ"

    @Test fun withAToken() {
        assertEquals("pn-provider=fcm;pn-prid=$token;pn-param=simple-sip-phone",
            PushRegistration.contactParameters(token, "simple-sip-phone"))
        assertEquals(7 * 24 * 3600, PushRegistration.expires(token, "simple-sip-phone"))
    }

    @Test fun withoutOne() {
        for ((t, project) in listOf(null to "simple-sip-phone", "" to "simple-sip-phone", token to "",
            "abc:def" to "simple-sip-phone", "$token;x=y" to "simple-sip-phone", token to "Simple_Sip")) {
            assertEquals("", PushRegistration.contactParameters(t, project))
            assertEquals(3600, PushRegistration.expires(t, project))
        }
    }
}
