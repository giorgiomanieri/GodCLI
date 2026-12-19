package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdateTest {
    private val sha = "ab".repeat(32)

    @Test fun `reads what a release says of its app`() {
        assertEquals(AppRelease(3, sha), AppRelease.parse("""{"versionCode":3,"sha256":"$sha","source":"x"}"""))
    }

    @Test fun `anything else is no release`() {
        for (text in listOf("", "Not Found", "{}", """{"versionCode":3}""", """{"versionCode":3,"sha256":"../x"}""")) assertNull(AppRelease.parse(text))
    }

    @Test fun `asks once a day`() {
        val day = 24 * 3_600_000L
        assertTrue(isTimeToAsk(askedAt = 0, now = 10 * day))
        assertFalse(isTimeToAsk(askedAt = 10 * day, now = 10 * day + 1000))
        assertTrue(isTimeToAsk(askedAt = 10 * day, now = 11 * day))
        // A clock set back must not silence it for long.
        assertTrue(isTimeToAsk(askedAt = 10 * day, now = 2 * day))
    }
}
