package com.godcli.android

import java.time.Instant
import java.time.ZoneOffset
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TimeAndStateTest {
    private val now = Instant.parse("2026-12-23T15:00:00Z")

    private fun message(iso: String) = messageTime(iso, now, ZoneOffset.UTC, Locale.ITALY)

    private fun row(iso: String) = rowTime(iso, now, ZoneOffset.UTC, Locale.ITALY, "ora", "ieri")

    @Test fun `under a message only the time, with the date of another day`() {
        assertEquals("09:05", message("2026-12-23T09:05:00Z"))
        assertTrue(message("2026-12-22T09:05:00Z").startsWith("22 "))
        assertTrue("2025" in message("2025-12-22T09:05:00.123456789+00:00"))
        assertEquals("", message(""))
    }

    @Test fun `beside a session how long ago`() {
        assertEquals("ora", row("2026-12-23T14:59:30Z"))
        assertEquals("08:00", row("2026-12-23T08:00:00Z"))
        assertEquals("ieri", row("2026-12-22T23:00:00Z"))
    }

    @Test fun `a limit starts again in minutes, hours or on a day`() {
        fun reset(iso: String) = resetTime(iso, now, ZoneOffset.UTC, Locale.ITALY)
        assertEquals(ResetTime.Minutes(30), reset("2026-12-23T15:30:00Z"))
        assertEquals(ResetTime.Hours(3), reset("2026-12-23T18:00:00Z"))
        assertTrue(reset("2026-12-28T08:00:00Z") is ResetTime.At)
        assertNull(reset(""))
    }

    private val ref = Ref("claude", "s")

    private fun attention(provider: String = "claude", question: TerminalQuestion? = null) =
        ServerEvent.Attention(Ref(provider, "s"), "C:/p", "prompt", question)

    @Test fun `the terminal's question goes once the agent works or writes`() {
        val state = LiveState()
        state.apply(attention())
        state.apply(ServerEvent.Activity(ref, "working", "", false))
        assertTrue(state.attention.isEmpty())
        state.apply(attention())
        state.apply(ServerEvent.Messages(ref, emptyList()))
        assertTrue(state.attention.isEmpty())
        state.apply(attention("codex", TerminalQuestion("q", "prompt", "", null)))
        state.apply(ServerEvent.Messages(Ref("codex", "s"), emptyList()))
        assertEquals(1, state.attention.size)
    }

    @Test fun `a session going on under another id keeps its state, a closed one loses it`() {
        val state = LiveState()
        state.load(listOf(LiveSession(ref, "working")))
        state.apply(ServerEvent.SessionStarted(Ref("claude", "n"), "s"))
        assertEquals(mapOf("claude:n" to "working"), state.live)
        state.apply(ServerEvent.Activity(Ref("claude", "n"), "idle", "", true))
        assertTrue(state.live.isEmpty())
    }
}
