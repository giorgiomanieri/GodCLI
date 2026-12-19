package com.godcli.android

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppLockTest {
    private val minute = 60_000L

    @Test fun `it asks when the app opens`() = assertTrue(AppLock.isNeeded(isEnabled = true, lastLeftAt = null, now = minute))

    @Test fun `it asks again after five minutes away, not before`() {
        assertFalse(AppLock.isNeeded(isEnabled = true, lastLeftAt = minute, now = 6 * minute - 1000))
        assertTrue(AppLock.isNeeded(isEnabled = true, lastLeftAt = minute, now = 6 * minute))
    }

    @Test fun `it never asks when it is off`() = assertFalse(AppLock.isNeeded(isEnabled = false, lastLeftAt = null, now = minute))
}
