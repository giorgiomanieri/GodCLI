package com.godcli.android

import android.annotation.SuppressLint
import android.app.AlertDialog
import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.DashPathEffect
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Rect
import android.graphics.RectF
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import java.io.ByteArrayOutputStream
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.sin

/** Draws the steps on a canvas in the picture's own pixels. */
class Painter(private val unit: Float) {
    private val stroke = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeCap = Paint.Cap.ROUND
        strokeJoin = Paint.Join.ROUND
    }
    private val words = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        typeface = Typeface.DEFAULT_BOLD
        textSize = unit * 9
    }

    private fun line(points: List<Point>) = Path().apply {
        moveTo(points.first().x, points.first().y)
        points.forEach { lineTo(it.x, it.y) }
    }

    /** [picture] is what [canvas] draws on: blur and pixel read it. */
    fun draw(canvas: Canvas, step: Step, picture: Bitmap?) {
        when (step) {
            is Step.Pen -> canvas.drawPath(line(step.points), stroked(step.color, unit * 1.6f))
            is Step.Highlight -> canvas.drawPath(line(step.points), stroked(step.color, unit * 7).apply { alpha = 110 })
            is Step.Box -> canvas.drawRoundRect(RectF(step.area.left, step.area.top, step.area.right, step.area.bottom), unit * 2, unit * 2, stroked(step.color, unit * 1.8f))
            is Step.Arrow -> {
                val paint = stroked(step.color, unit * 1.8f)
                canvas.drawLine(step.from.x, step.from.y, step.to.x, step.to.y, paint)
                val angle = atan2(step.to.y - step.from.y, step.to.x - step.from.x)
                val head = minOf(unit * 10, hypot(step.to.x - step.from.x, step.to.y - step.from.y) * 0.45f)
                val path = Path()
                path.moveTo(step.to.x - head * cos(angle - 0.55f), step.to.y - head * sin(angle - 0.55f))
                path.lineTo(step.to.x, step.to.y)
                path.lineTo(step.to.x - head * cos(angle + 0.55f), step.to.y - head * sin(angle + 0.55f))
                canvas.drawPath(path, paint)
            }
            is Step.Text -> {
                words.color = step.color
                step.text.split('\n').forEachIndexed { i, line -> canvas.drawText(line, step.at.x, step.at.y + i * words.fontSpacing, words) }
            }
            is Step.Blur -> if (picture != null) hide(canvas, picture, step.area, true)
            is Step.Pixel -> if (picture != null) hide(canvas, picture, step.area, false)
            is Step.Crop -> Unit
        }
    }

    fun textArea(step: Step.Text): Area {
        val lines = step.text.split('\n')
        val width = lines.maxOf { words.measureText(it) }
        return Area(step.at.x, step.at.y + words.ascent(), step.at.x + width, step.at.y + (lines.size - 1) * words.fontSpacing + words.descent())
    }

    private fun stroked(color: Int, width: Float) = stroke.apply {
        this.color = color
        strokeWidth = width
    }

    /** Smooth (blur) or in blocks (pixel): the area shrunk and drawn back large. */
    private fun hide(canvas: Canvas, picture: Bitmap, area: Area, isSmooth: Boolean) {
        val from = Rect(area.left.toInt(), area.top.toInt(), area.right.toInt(), area.bottom.toInt())
        if (!from.intersect(0, 0, picture.width, picture.height) || from.width() < 2 || from.height() < 2) return
        val block = (unit * if (isSmooth) 6 else 5).coerceAtLeast(4f)
        val small = Bitmap.createScaledBitmap(
            Bitmap.createBitmap(picture, from.left, from.top, from.width(), from.height()),
            (from.width() / block).toInt().coerceAtLeast(1),
            (from.height() / block).toInt().coerceAtLeast(1),
            true,
        )
        canvas.drawBitmap(small, null, from, Paint().apply { isFilterBitmap = isSmooth })
    }
}

/** The picture being edited: touching it draws with the chosen tool. */
@SuppressLint("ViewConstructor", "ClickableViewAccessibility")
class EditorView(context: Context, private val source: Bitmap, private val changed: () -> Unit, private val askText: (Point) -> Unit) : View(context) {
    val history = History()
    var tool = Tool.ARROW
        set(value) {
            field = value
            cropArea = if (value == Tool.CROP) history.crop(source.width, source.height) else null
            invalidate()
        }
    var color = COLORS.first()
    var ratio: Float? = null
        set(value) {
            field = value
            if (tool == Tool.CROP) {
                cropArea = cropOf(whole, value)
                commitCrop()
            }
        }

    private val whole = Area(0f, 0f, source.width.toFloat(), source.height.toFloat())
    private val painter = Painter(maxOf(source.width, source.height) / 360f)
    private var drawn: Bitmap = render()
    private val matrix2 = Matrix()
    private var current: Step? = null
    private var cropArea: Area? = null
    private var corner = -1
    private var start = Point(0f, 0f)
    private var moving: Step.Text? = null
    private val points = mutableListOf<Point>()

    /** The source with every step but the crop on it. */
    private fun render(): Bitmap {
        val result = source.copy(Bitmap.Config.ARGB_8888, true)
        val canvas = Canvas(result)
        history.steps.forEach { painter.draw(canvas, it, result) }
        return result
    }

    private fun redraw() {
        drawn = render()
        if (tool == Tool.CROP) cropArea = history.crop(source.width, source.height)
        changed()
        invalidate()
    }

    private fun add(step: Step) {
        history.add(step)
        redraw()
    }

    fun undo() {
        history.undo()
        redraw()
    }

    fun redo() {
        history.redo()
        redraw()
    }

    fun write(at: Point, text: String) = add(Step.Text(at, text, color))

    private fun commitCrop() {
        val area = cropArea ?: return
        if (area != history.crop(source.width, source.height)) add(Step.Crop(area))
        invalidate()
    }

    /** The finished picture. */
    fun result(): Bitmap {
        val area = history.crop(source.width, source.height)
        val left = area.left.toInt().coerceIn(0, source.width - 1)
        val top = area.top.toInt().coerceIn(0, source.height - 1)
        return Bitmap.createBitmap(drawn, left, top, area.width.toInt().coerceIn(1, source.width - left), area.height.toInt().coerceIn(1, source.height - top))
    }

    /** What is on screen: the whole picture while cropping, else what the crop keeps. */
    private fun visible() = if (tool == Tool.CROP) whole else history.crop(source.width, source.height)

    private fun place() {
        val area = visible()
        val inset = if (tool == Tool.CROP) context.dp(16).toFloat() else 0f
        val scale = minOf((width - inset * 2) / area.width, (height - inset * 2) / area.height)
        matrix2.setTranslate(-area.left, -area.top)
        matrix2.postScale(scale, scale)
        matrix2.postTranslate((width - area.width * scale) / 2, (height - area.height * scale) / 2)
    }

    private fun toPicture(x: Float, y: Float): Point {
        val inverse = Matrix()
        matrix2.invert(inverse)
        val at = floatArrayOf(x, y)
        inverse.mapPoints(at)
        return Point(at[0].coerceIn(0f, source.width.toFloat()), at[1].coerceIn(0f, source.height.toFloat()))
    }

    private fun onScreen(area: Area) = RectF(area.left, area.top, area.right, area.bottom).also(matrix2::mapRect)

    override fun onDraw(canvas: Canvas) {
        place()
        canvas.save()
        canvas.concat(matrix2)
        val area = visible()
        canvas.clipRect(area.left, area.top, area.right, area.bottom)
        canvas.drawBitmap(drawn, 0f, 0f, Paint(Paint.FILTER_BITMAP_FLAG))
        current?.let { step -> if (step !is Step.Blur && step !is Step.Pixel) painter.draw(canvas, step, null) }
        canvas.restore()
        val line = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeWidth = context.dp(1.5f).toFloat()
            color = Color.WHITE
        }
        val pending = current
        if (pending is Step.Blur || pending is Step.Pixel) {
            val box = if (pending is Step.Blur) pending.area else (pending as Step.Pixel).area
            line.pathEffect = DashPathEffect(floatArrayOf(context.dp(6).toFloat(), context.dp(4).toFloat()), 0f)
            canvas.drawRect(onScreen(box), line)
        }
        cropArea?.let { crop ->
            val box = onScreen(crop)
            val shade = Paint().apply { color = 0x99000000.toInt() }
            val picture = onScreen(whole)
            canvas.drawRect(picture.left, picture.top, picture.right, box.top, shade)
            canvas.drawRect(picture.left, box.bottom, picture.right, picture.bottom, shade)
            canvas.drawRect(picture.left, box.top, box.left, box.bottom, shade)
            canvas.drawRect(box.right, box.top, picture.right, box.bottom, shade)
            canvas.drawRect(box, line)
            val knob = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = Color.WHITE }
            for ((x, y) in listOf(box.left to box.top, box.right to box.top, box.right to box.bottom, box.left to box.bottom)) {
                canvas.drawCircle(x, y, context.dp(10).toFloat(), knob)
            }
        }
    }

    override fun onTouchEvent(event: MotionEvent): Boolean {
        val at = toPicture(event.x, event.y)
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                start = at
                points.clear()
                points.add(at)
                current = null
                if (tool == Tool.CROP) {
                    val box = onScreen(cropArea ?: whole)
                    val corners = listOf(box.left to box.top, box.right to box.top, box.right to box.bottom, box.left to box.bottom)
                    corner = corners.indices.minBy { hypot(corners[it].first - event.x, corners[it].second - event.y) }
                        .takeIf { hypot(corners[it].first - event.x, corners[it].second - event.y) < context.dp(48) } ?: -1
                }
                if (tool == Tool.TEXT) {
                    moving = history.steps.filterIsInstance<Step.Text>().lastOrNull {
                        val area = painter.textArea(it)
                        at.x in area.left..area.right && at.y in area.top..area.bottom
                    }
                }
            }
            MotionEvent.ACTION_MOVE -> {
                points.add(at)
                when (tool) {
                    Tool.CROP -> if (corner >= 0) {
                        cropArea = dragCorner(cropArea ?: whole, corner, at, ratio, whole, maxOf(source.width, source.height) / 20f)
                    }
                    Tool.PEN -> current = Step.Pen(points.toList(), color)
                    Tool.HIGHLIGHT -> current = Step.Highlight(points.toList(), color)
                    Tool.ARROW -> current = Step.Arrow(start, at, color)
                    Tool.BOX -> current = Step.Box(Area.of(start, at), color)
                    Tool.BLUR -> current = Step.Blur(Area.of(start, at))
                    Tool.PIXEL -> current = Step.Pixel(Area.of(start, at))
                    Tool.TEXT -> moving?.let { old ->
                        val moved = old.copy(at = Point(old.at.x + at.x - start.x, old.at.y + at.y - start.y))
                        history.replace(old, moved)
                        moving = moved
                        start = at
                        redraw()
                    }
                }
                invalidate()
            }
            MotionEvent.ACTION_UP -> {
                val step = current
                current = null
                when {
                    tool == Tool.CROP -> if (corner >= 0) commitCrop()
                    tool == Tool.TEXT -> if (moving == null) askText(at)
                    // A tap leaves nothing behind.
                    step != null && hypot(at.x - start.x, at.y - start.y) * scaleOnScreen() > context.dp(6) || (step is Step.Pen && points.size > 2) -> add(step!!)
                    else -> Unit
                }
                moving = null
                invalidate()
            }
            MotionEvent.ACTION_CANCEL -> {
                current = null
                moving = null
                invalidate()
            }
        }
        return true
    }

    private fun scaleOnScreen(): Float {
        val values = FloatArray(9)
        matrix2.getValues(values)
        return values[Matrix.MSCALE_X]
    }

    companion object {
        val COLORS = listOf(0xFFFF5A52.toInt(), 0xFFFFC53D.toInt(), 0xFF3DDC84.toInt(), 0xFF4EA1FF.toInt(), Color.WHITE, Color.BLACK)
    }
}

/** The editor over the whole screen; [done] gets the finished picture and its type. */
class Editor(private val host: Viewer.Host) {
    private val context get() = host.context
    private var screen: View? = null

    val isShown get() = screen != null

    fun show(source: Bitmap, isPng: Boolean, done: (ByteArray, String) -> Unit) {
        close()
        lateinit var editor: EditorView
        val colors = context.row().apply { gravity = Gravity.CENTER }
        val shapes = context.row().apply { gravity = Gravity.CENTER }
        val tools = context.row()
        val undo = context.iconButton(R.drawable.ic_undo, R.string.undo, R.color.white) { editor.undo() }
        val redo = context.iconButton(R.drawable.ic_redo, R.string.redo, R.color.white) { editor.redo() }
        val states = {
            undo.able(editor.history.canUndo)
            redo.able(editor.history.canRedo)
        }
        editor = EditorView(context, source, states) { at -> askText(at, editor) }

        fun paintColors() {
            colors.removeAllViews()
            for (value in EditorView.COLORS) {
                val dot = View(context)
                dot.background = GradientDrawable().apply {
                    shape = GradientDrawable.OVAL
                    setColor(value)
                    setStroke(context.dp(if (value == editor.color) 3 else 1), if (value == editor.color) Color.WHITE else 0xFF666666.toInt())
                }
                dot.contentDescription = context.getString(R.string.color)
                dot.isClickable = true
                dot.setOnClickListener {
                    editor.color = value
                    paintColors()
                }
                colors.addView(dot, params(context.dp(32), context.dp(32)).apply { marginStart = context.dp(8); marginEnd = context.dp(8) })
            }
        }

        fun paintShapes(chosen: Float?) {
            shapes.removeAllViews()
            val list = listOf(context.getString(R.string.free) to null, "1:1" to 1f, "4:3" to 4f / 3, "16:9" to 16f / 9)
            for ((name, value) in list) {
                val item = context.label(name, 14f, R.color.white).apply {
                    pad(14, 6)
                    if (value == chosen) background = context.box(R.color.editor_chip, 16f)
                    isClickable = true
                    setOnClickListener {
                        editor.ratio = value
                        paintShapes(value)
                    }
                }
                shapes.addView(item, params(WRAP).apply { marginStart = context.dp(6); marginEnd = context.dp(6) })
            }
        }

        val names = listOf(
            Triple(Tool.CROP, R.drawable.ic_crop, R.string.crop),
            Triple(Tool.PEN, R.drawable.ic_pencil, R.string.pen),
            Triple(Tool.ARROW, R.drawable.ic_arrow, R.string.arrow),
            Triple(Tool.BOX, R.drawable.ic_rect, R.string.box),
            Triple(Tool.HIGHLIGHT, R.drawable.ic_highlight, R.string.highlight),
            Triple(Tool.TEXT, R.drawable.ic_text, R.string.text_tool),
            Triple(Tool.BLUR, R.drawable.ic_blur, R.string.blur),
            Triple(Tool.PIXEL, R.drawable.ic_pixel, R.string.pixel),
        )

        fun paintTools() {
            tools.removeAllViews()
            for ((tool, icon, name) in names) {
                val picture = ImageView(context).apply {
                    setImageResource(icon)
                    imageTintList = ColorStateList.valueOf(Color.WHITE)
                }
                val caption = context.label(context.getString(name), 10f, R.color.white).apply {
                    gravity = Gravity.CENTER
                    isSingleLine = true
                }
                val item = context.column(picture.sized(MATCH, context.dp(22)), caption.sized(MATCH))
                item.pad(0, 6)
                if (tool == editor.tool) item.background = context.box(R.color.editor_tool, 10f)
                item.contentDescription = context.getString(name)
                item.isClickable = true
                item.setOnClickListener {
                    editor.tool = tool
                    paintTools()
                    colors.visibility = when (tool) {
                        Tool.CROP -> View.GONE
                        Tool.BLUR, Tool.PIXEL -> View.INVISIBLE
                        else -> View.VISIBLE
                    }
                    shapes.visibility = if (tool == Tool.CROP) View.VISIBLE else View.GONE
                    if (tool == Tool.CROP) paintShapes(editor.ratio)
                }
                tools.addView(item, params(0, WRAP, 1f))
            }
        }

        val finish = context.pill(context.getString(R.string.done), true) {
            val bitmap = editor.result()
            val out = ByteArrayOutputStream()
            var type = if (isPng) "image/png" else "image/jpeg"
            bitmap.compress(if (isPng) Bitmap.CompressFormat.PNG else Bitmap.CompressFormat.JPEG, 92, out)
            // Over the server's limit as PNG: as JPEG it fits.
            if (out.size() > MAX_UPLOAD_BYTES) {
                out.reset()
                type = "image/jpeg"
                bitmap.compress(Bitmap.CompressFormat.JPEG, 88, out)
            }
            close()
            done(out.toByteArray(), type)
        }
        finish.minHeight = context.dp(34)
        finish.pad(20, 4)
        val top = context.row(
            context.iconButton(R.drawable.ic_close, R.string.close, R.color.white) { close() },
            View(context).sized(0, 1, 1f),
            undo,
            redo,
            View(context).sized(0, 1, 1f),
            finish.sized(WRAP),
        )
        top.pad(8, 6)
        colors.pad(0, 10)
        shapes.pad(0, 10)
        shapes.visibility = View.GONE
        tools.pad(4, 8)
        val page = context.column(top, editor.sized(MATCH, 0, 1f), colors.sized(MATCH), shapes.sized(MATCH), tools.sized(MATCH))
        paintColors()
        paintTools()
        states()
        screen = FrameLayout(context).apply {
            setBackgroundColor(Color.BLACK)
            isClickable = true
            addView(page)
        }
        host.cover(screen!!)
    }

    private fun askText(at: Point, editor: EditorView) {
        val input = EditText(context).apply { setHint(R.string.write_text) }
        AlertDialog.Builder(context)
            .setView(input)
            .setNegativeButton(R.string.cancel, null)
            .setPositiveButton(R.string.ok) { _, _ -> input.text.toString().trim().takeIf { it.isNotEmpty() }?.let { editor.write(at, it) } }
            .show()
        input.requestFocus()
    }

    fun close() {
        val shown = screen ?: return
        screen = null
        host.uncover(shown)
    }
}
