package com.royhoshen2023.sipphone.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class BackgroundHelpTest {
    @Test fun makersWithTheirOwnBatterySavers() {
        for ((maker, start) in listOf("samsung" to "Samsung", "Xiaomi" to "Xiaomi", "POCO" to "Xiaomi", "HONOR" to "Huawei",
            "OnePlus" to "OnePlus", "realme" to "OnePlus", "vivo" to "vivo")) {
            val steps = backgroundHelp(maker, "SipPhone")
            assertEquals(maker, 2, steps.size)
            assertTrue(maker, steps[0].startsWith(start))
            assertTrue(steps[1].startsWith("Don't force-stop SipPhone"))
        }
    }

    @Test fun stockAndroidNeedsOnlyTheGeneralAdvice() {
        for (maker in listOf("Google", "motorola", "Nothing", "")) {
            assertEquals(1, backgroundHelp(maker, "SipPhone Dev").size)
        }
    }
}
