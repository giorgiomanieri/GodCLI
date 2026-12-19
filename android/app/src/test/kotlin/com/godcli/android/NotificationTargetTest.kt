package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.json.JSONObject
import org.junit.Test

class NotificationTargetTest {
    @Test fun `every notification opens the start page`() {
        for (id in listOf("3e5d6d5e-1b41_A", null, "", "a/../b", "a?x=1", "a#b", "//evil.example", "a b", "a\n", "'+x+'")) {
            assertEquals("/", NotificationTarget.path(id))
        }
    }

    @Test fun `a session on screen has seen each of its own notifications, and no other`() {
        for (code in listOf("question.asked", "permission.required", "agent.notification")) {
            assertTrue(NotificationTarget.isSeen("claude:s-1:$code", "/session/s-1"))
            assertFalse(NotificationTarget.isSeen("claude:s-12:$code", "/session/s-1"))
        }
        assertTrue(NotificationTarget.isSeen("s-1", "/session/s-1"))
        for (path in listOf(null, "/", "/session/", "/session/claude")) assertFalse(NotificationTarget.isSeen("claude:s-1:question.asked", path))
        for (tag in listOf(null, "", "claude:none:question.asked")) assertFalse(NotificationTarget.isSeen(tag, "/session/s-1"))
    }

    @Test fun `a dismiss message names the page of its session, a notification none`() {
        assertEquals("/session/s-1", NotificationTarget.dismissedPath(JSONObject("""{"type":"dismiss","data":{"sessionId":"s-1"}}""")))
        assertEquals("/", NotificationTarget.dismissedPath(JSONObject("""{"type":"dismiss","data":{"sessionId":"a/../b"}}""")))
        assertEquals("/", NotificationTarget.dismissedPath(JSONObject("""{"type":"dismiss"}""")))
        assertNull(NotificationTarget.dismissedPath(JSONObject("""{"title":"Clima","body":"Claude: attende","data":{"sessionId":"s-1"}}""")))
    }
}
