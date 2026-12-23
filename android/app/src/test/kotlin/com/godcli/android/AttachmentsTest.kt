package com.godcli.android

import java.io.ByteArrayInputStream
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AttachmentsTest {
    @Test fun `only pictures another app lends are taken`() {
        assertTrue(isSharedPhoto("content", "image/png"))
        assertFalse(isSharedPhoto("file", "image/png"))
        assertFalse(isSharedPhoto("content", "text/plain"))
        assertFalse(isSharedPhoto(null, null))
    }

    @Test fun `a file over the limit is not read`() {
        assertEquals(5, readUpTo(ByteArrayInputStream(ByteArray(5)), 5)?.size)
        assertNull(readUpTo(ByteArrayInputStream(ByteArray(6)), 5))
    }

    @Test fun `a saved file keeps a plain name`() {
        assertEquals("a_b.png", downloadName("x/a:b.png", false))
        assertEquals("video.mp4", downloadName("video", true))
        assertEquals("file.jpg", downloadName("..", false))
    }

    @Test fun `sizes are written short`() {
        assertEquals("12 B", formatSize(12))
        assertEquals("2 KB", formatSize(2048))
    }

    @Test fun `a picture of the markdown becomes a link`() {
        assertEquals("vedi [🖼 a.png](out/a.png)", imagesAsLinks("vedi ![](out/a.png)"))
    }
}
