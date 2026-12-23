package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class EditorModelTest {
    private val whole = Area(0f, 0f, 160f, 90f)

    @Test fun `a crop of a shape is the largest one inside, centred`() {
        assertEquals(whole, cropOf(whole, null))
        assertEquals(Area(35f, 0f, 125f, 90f), cropOf(whole, 1f))
        assertEquals(Area(20f, 0f, 140f, 90f), cropOf(whole, 4f / 3))
    }

    @Test fun `a dragged corner stays inside the picture and keeps the shape`() {
        assertEquals(Area(0f, 0f, 100f, 60f), dragCorner(whole, 2, Point(100f, 60f), null, whole, 10f))
        assertEquals(Area(0f, 0f, 160f, 90f), dragCorner(whole, 2, Point(900f, 900f), null, whole, 10f))
        assertEquals(Area(150f, 80f, 160f, 90f), dragCorner(whole, 0, Point(900f, 900f), null, whole, 10f))
        val square = dragCorner(whole, 2, Point(50f, 20f), 1f, whole, 10f)
        assertEquals(square.width, square.height, 0.01f)
        assertTrue(square.right <= 160f && square.bottom <= 90f)
    }

    @Test fun `steps are undone and redone, and a new one forgets the undone`() {
        val history = History()
        val crop = Step.Crop(Area(1f, 2f, 3f, 4f))
        history.add(Step.Arrow(Point(0f, 0f), Point(1f, 1f), 1))
        history.add(crop)
        assertEquals(crop.area, history.crop(160, 90))
        history.undo()
        assertEquals(whole, history.crop(160, 90))
        history.redo()
        assertEquals(2, history.steps.size)
        history.undo()
        history.add(Step.Blur(whole))
        assertTrue(!history.canRedo && history.canUndo)
    }

    @Test fun `an area is the same whichever corner it starts from`() {
        assertEquals(Area(1f, 2f, 3f, 4f), Area.of(Point(3f, 4f), Point(1f, 2f)))
    }
}
