package com.godcli.android

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FilePickerTest {
    @Test fun `a photo is offered where a picture can go`() {
        assertTrue(takesPhotos(emptyArray()))
        assertTrue(takesPhotos(arrayOf("")))
        assertTrue(takesPhotos(arrayOf("*/*")))
        assertTrue(takesPhotos(arrayOf("application/pdf", "image/*")))
        assertTrue(takesPhotos(arrayOf(".png", ".JPG")))
    }

    @Test fun `a photo is not offered for other files`() {
        assertFalse(takesPhotos(arrayOf("application/json")))
        assertFalse(takesPhotos(arrayOf(".zip")))
    }
}
