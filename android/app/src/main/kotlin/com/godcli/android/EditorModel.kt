package com.godcli.android

/* The image editor without Android: its steps, undo and redo, and the crop. */

data class Point(val x: Float, val y: Float)

data class Area(val left: Float, val top: Float, val right: Float, val bottom: Float) {
    val width get() = right - left
    val height get() = bottom - top

    companion object {
        fun of(a: Point, b: Point) = Area(minOf(a.x, b.x), minOf(a.y, b.y), maxOf(a.x, b.x), maxOf(a.y, b.y))
    }
}

enum class Tool { CROP, PEN, ARROW, BOX, HIGHLIGHT, TEXT, BLUR, PIXEL }

/** One change, in the picture's own pixels. */
sealed interface Step {
    data class Pen(val points: List<Point>, val color: Int) : Step
    data class Highlight(val points: List<Point>, val color: Int) : Step
    data class Arrow(val from: Point, val to: Point, val color: Int) : Step
    data class Box(val area: Area, val color: Int) : Step
    data class Text(val at: Point, val text: String, val color: Int) : Step
    data class Blur(val area: Area) : Step
    data class Pixel(val area: Area) : Step
    data class Crop(val area: Area) : Step
}

class History {
    private val done = mutableListOf<Step>()
    private val undone = mutableListOf<Step>()

    val steps: List<Step> get() = done
    val canUndo get() = done.isNotEmpty()
    val canRedo get() = undone.isNotEmpty()

    fun add(step: Step) {
        done.add(step)
        undone.clear()
    }

    fun undo() {
        done.removeLastOrNull()?.let(undone::add)
    }

    fun redo() {
        undone.removeLastOrNull()?.let(done::add)
    }

    /** A text dragged elsewhere takes its own place. */
    fun replace(old: Step, new: Step) {
        val at = done.indexOf(old)
        if (at >= 0) done[at] = new
    }

    /** What of the picture stays: the last crop, else all of it. */
    fun crop(width: Int, height: Int): Area = (done.lastOrNull { it is Step.Crop } as Step.Crop?)?.area ?: Area(0f, 0f, width.toFloat(), height.toFloat())
}

/** The largest area of the given shape (width / height) inside [bounds], centred; all of it when free. */
fun cropOf(bounds: Area, ratio: Float?): Area {
    if (ratio == null) return bounds
    val width = minOf(bounds.width, bounds.height * ratio)
    val height = width / ratio
    val left = bounds.left + (bounds.width - width) / 2
    val top = bounds.top + (bounds.height - height) / 2
    return Area(left, top, left + width, top + height)
}

/**
 * The area after dragging a corner (0 top left, 1 top right, 2 bottom right,
 * 3 bottom left) to [to]: inside [bounds], no smaller than [min], the shape kept.
 */
fun dragCorner(area: Area, corner: Int, to: Point, ratio: Float?, bounds: Area, min: Float): Area {
    val isLeft = corner == 0 || corner == 3
    val isTop = corner == 0 || corner == 1
    val anchorX = if (isLeft) area.right else area.left
    val anchorY = if (isTop) area.bottom else area.top
    val roomX = if (isLeft) anchorX - bounds.left else bounds.right - anchorX
    val roomY = if (isTop) anchorY - bounds.top else bounds.bottom - anchorY
    var width = (if (isLeft) anchorX - to.x else to.x - anchorX).coerceIn(minOf(min, roomX), roomX)
    var height = (if (isTop) anchorY - to.y else to.y - anchorY).coerceIn(minOf(min, roomY), roomY)
    if (ratio != null) {
        width = minOf(maxOf(width, height * ratio), roomX, roomY * ratio)
        height = width / ratio
    }
    val left = if (isLeft) anchorX - width else anchorX
    val top = if (isTop) anchorY - height else anchorY
    return Area(left, top, left + width, top + height)
}
