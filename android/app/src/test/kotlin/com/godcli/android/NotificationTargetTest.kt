package com.godcli.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NotificationTargetTest {
    @Test fun `a notification opens its session`() {
        assertEquals(Ref("codex", "3e5d6d5e-1b41_A"), NotificationTarget.session("3e5d6d5e-1b41_A", "codex"))
        assertEquals(Ref("claude", "s-1"), NotificationTarget.session("s-1", null))
        assertEquals(Ref("claude", "s-1"), NotificationTarget.session("s-1", "../x"))
    }

    @Test fun `nothing but a session's id goes through`() {
        for (id in listOf(null, "", "a/../b", "a?x=1", "a#b", "//evil.example", "a b", "a\n", "'+x+'")) {
            assertNull(NotificationTarget.session(id, "claude"))
        }
    }

    @Test fun `a session on screen has seen each of its own notifications, and no other`() {
        for (code in listOf("question.asked", "permission.required", "agent.notification")) {
            assertTrue(NotificationTarget.isSeen("claude:s-1:$code", "s-1"))
            assertFalse(NotificationTarget.isSeen("claude:s-12:$code", "s-1"))
        }
        assertTrue(NotificationTarget.isSeen("s-1", "s-1"))
        assertFalse(NotificationTarget.isSeen("claude:s-1:question.asked", ""))
        for (tag in listOf(null, "", "claude:none:question.asked")) assertFalse(NotificationTarget.isSeen(tag, "s-1"))
    }

    @Test fun `a dismiss message names its session, a notification none`() {
        assertEquals("s-1", NotificationTarget.dismissedSession(JSONObject("""{"type":"dismiss","data":{"sessionId":"s-1"}}""")))
        assertEquals("", NotificationTarget.dismissedSession(JSONObject("""{"type":"dismiss","data":{"sessionId":"a/../b"}}""")))
        assertEquals("", NotificationTarget.dismissedSession(JSONObject("""{"type":"dismiss"}""")))
        assertNull(NotificationTarget.dismissedSession(JSONObject("""{"title":"Clima","body":"Claude: attende","data":{"sessionId":"s-1"}}""")))
    }
}
