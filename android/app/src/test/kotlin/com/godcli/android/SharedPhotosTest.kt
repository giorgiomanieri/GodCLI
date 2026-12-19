package com.godcli.android

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SharedPhotosTest {
    @Test fun `only pictures another app lends are taken`() {
        assertTrue(isSharedPhoto("content", "image/jpeg"))
        assertFalse(isSharedPhoto("file", "image/jpeg"))
        assertFalse(isSharedPhoto("content", "application/pdf"))
        assertFalse(isSharedPhoto("content", null))
    }

    @Test fun `the page gets the name, the type and the bytes`() {
        val message = JSONObject(photoMessage("foto \"1\".jpg", "image/jpeg", "uno".toByteArray(), 2))
        assertEquals("foto \"1\".jpg", message.getString("name"))
        assertEquals("image/jpeg", message.getString("type"))
        assertEquals("dW5v", message.getString("data"))
        assertEquals(2, message.getInt("remaining"))
    }
}
