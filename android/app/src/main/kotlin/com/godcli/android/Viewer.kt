package com.godcli.android

import android.annotation.SuppressLint
import android.content.Context
import android.content.res.Configuration
import android.graphics.Matrix
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.view.GestureDetector
import android.view.Gravity
import android.view.MotionEvent
import android.view.ScaleGestureDetector
import android.view.View
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.MediaController
import android.widget.TextView
import android.widget.VideoView
import androidx.core.graphics.Insets

/** A picture that zooms with two fingers or a double tap; unzoomed, a swipe asks for the next one. A tap is its click. */
@SuppressLint("ViewConstructor", "ClickableViewAccessibility")
class ZoomImageView(context: Context, private val onSwipe: (Int) -> Unit) : ImageView(context) {
    private val matrix2 = Matrix()
    private var zoom = 1f

    private val scaler = ScaleGestureDetector(context, object : ScaleGestureDetector.SimpleOnScaleGestureListener() {
        override fun onScale(detector: ScaleGestureDetector): Boolean {
            zoomBy(detector.scaleFactor, detector.focusX, detector.focusY)
            return true
        }
    })
    private val gestures = GestureDetector(context, object : GestureDetector.SimpleOnGestureListener() {
        override fun onDown(e: MotionEvent) = true

        override fun onSingleTapConfirmed(e: MotionEvent) = performClick()

        override fun onDoubleTap(e: MotionEvent): Boolean {
            if (zoom > 1.01f) reset() else zoomBy(2.5f, e.x, e.y)
            return true
        }

        override fun onScroll(e1: MotionEvent?, e2: MotionEvent, distanceX: Float, distanceY: Float): Boolean {
            if (zoom <= 1.01f) return false
            matrix2.postTranslate(-distanceX, -distanceY)
            apply()
            return true
        }

        override fun onFling(e1: MotionEvent?, e2: MotionEvent, velocityX: Float, velocityY: Float): Boolean {
            if (zoom > 1.01f || e1 == null) return false
            val dx = e2.x - e1.x
            if (kotlin.math.abs(dx) < context.dp(60) || kotlin.math.abs(dx) < kotlin.math.abs(e2.y - e1.y)) return false
            onSwipe(if (dx < 0) 1 else -1)
            return true
        }
    })

    init {
        scaleType = ScaleType.MATRIX
        setOnTouchListener { _, event ->
            scaler.onTouchEvent(event)
            gestures.onTouchEvent(event)
            true
        }
    }

    override fun setImageDrawable(drawable: Drawable?) {
        super.setImageDrawable(drawable)
        reset()
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        reset()
    }

    fun reset() {
        val picture = drawable ?: return
        if (width == 0 || picture.intrinsicWidth <= 0) return
        zoom = 1f
        val fit = minOf(width.toFloat() / picture.intrinsicWidth, height.toFloat() / picture.intrinsicHeight)
        matrix2.setScale(fit, fit)
        matrix2.postTranslate((width - picture.intrinsicWidth * fit) / 2, (height - picture.intrinsicHeight * fit) / 2)
        imageMatrix = matrix2
    }

    private fun zoomBy(factor: Float, x: Float, y: Float) {
        val next = (zoom * factor).coerceIn(1f, 8f)
        matrix2.postScale(next / zoom, next / zoom, x, y)
        zoom = next
        apply()
    }

    /** Never dragged further than its edges; a side smaller than the screen stays centred. */
    private fun apply() {
        val picture = drawable ?: return
        val box = android.graphics.RectF(0f, 0f, picture.intrinsicWidth.toFloat(), picture.intrinsicHeight.toFloat())
        matrix2.mapRect(box)
        val dx = when {
            box.width() <= width -> (width - box.width()) / 2 - box.left
            box.left > 0 -> -box.left
            box.right < width -> width - box.right
            else -> 0f
        }
        val dy = when {
            box.height() <= height -> (height - box.height()) / 2 - box.top
            box.top > 0 -> -box.top
            box.bottom < height -> height - box.bottom
            else -> 0f
        }
        matrix2.postTranslate(dx, dy)
        imageMatrix = matrix2
    }
}

/** Pictures and videos on the whole screen: swipe, zoom, download, edit. The buttons lie over them, and come and go with a tap. */
class Viewer(private val host: Host) {
    interface Host {
        val context: Context
        val api: Api
        val pictures: Pictures

        fun download(media: Media)

        fun editImage(media: Media)

        /** Hands it to another app: on the clipboard, or through the share sheet. */
        fun copyImage(media: Media)

        fun share(media: Media)

        fun toast(text: Int)

        /** The buttons came or went, and the system bars with them. */
        fun onViewerBars()

        /** Puts a screen over the chat, or takes it away. */
        fun cover(view: View)

        fun uncover(view: View)
    }

    private val context get() = host.context
    private var media = emptyList<Media>()
    private var index = 0
    private var view: FrameLayout? = null
    private lateinit var stage: FrameLayout
    private lateinit var page: LinearLayout
    private lateinit var middle: View
    private lateinit var counter: TextView
    private lateinit var dots: LinearLayout
    private lateinit var hint: TextView
    private lateinit var edit: View
    private lateinit var copy: View
    private var video: VideoView? = null

    val isShown get() = view != null

    /** The buttons are on the screen: at first only upright, where the picture leaves them room. */
    var hasBars = true
        private set

    fun show(list: List<Media>, start: Int) {
        if (list.isEmpty()) return
        close()
        media = list
        index = start.coerceIn(0, list.size - 1)
        counter = context.label("", 15f, R.color.white, true).apply { gravity = Gravity.CENTER }
        edit = context.iconButton(R.drawable.ic_pencil, R.string.edit, R.color.white) { host.editImage(media[index]) }
        copy = context.iconButton(R.drawable.ic_copy, R.string.copy, R.color.white) { host.copyImage(media[index]) }
        val top = context.row(
            context.iconButton(R.drawable.ic_close, R.string.close, R.color.white) { close() },
            counter.sized(0, WRAP, 1f),
            edit,
            copy,
            context.iconButton(R.drawable.ic_share, R.string.share, R.color.white) { host.share(media[index]) },
            context.iconButton(R.drawable.ic_download, R.string.download, R.color.white) { host.download(media[index]) },
        )
        top.pad(8, 6)
        stage = FrameLayout(context)
        dots = context.row().apply { gravity = Gravity.CENTER }
        hint = context.label("", 12f, R.color.white).apply { gravity = Gravity.CENTER }
        hint.setTextColor(0xD9FFFFFF.toInt())
        middle = View(context)
        page = context.column(top, middle.sized(MATCH, 0, 1f), dots.sized(MATCH, context.dp(20)), hint.sized(MATCH))
        page.background = shade()
        hasBars = isUpright(context.resources.configuration)
        page.visibility = if (hasBars) View.VISIBLE else View.INVISIBLE
        view = object : FrameLayout(context) {
            private var wasUpright = isUpright(resources.configuration)

            override fun onConfigurationChanged(newConfig: Configuration) {
                super.onConfigurationChanged(newConfig)
                val upright = isUpright(newConfig)
                if (upright != wasUpright && video == null) showBars(upright)
                wasUpright = upright
            }
        }.apply {
            setBackgroundColor(context.getColor(R.color.black))
            isClickable = true
            addView(stage, FrameLayout.LayoutParams(MATCH, MATCH))
            addView(page, FrameLayout.LayoutParams(MATCH, MATCH))
        }
        host.cover(view!!)
        showCurrent()
    }

    fun close() {
        val shown = view ?: return
        video?.stopPlayback()
        video = null
        view = null
        host.uncover(shown)
    }

    /** Keeps the buttons, not the picture, clear of the system bars and the camera. */
    fun keepClear(edges: Insets) {
        if (isShown) page.setPadding(edges.left, edges.top, edges.right, edges.bottom + context.dp(16))
    }

    private fun isUpright(configuration: Configuration) = configuration.orientation != Configuration.ORIENTATION_LANDSCAPE

    /** Dark at the top and at the bottom, so white buttons can be read over a bright picture. */
    private fun shade() = GradientDrawable(
        GradientDrawable.Orientation.TOP_BOTTOM,
        intArrayOf(0xB3000000.toInt(), 0, 0, 0xB3000000.toInt()),
    )

    private fun showBars(on: Boolean) {
        if (!isShown || on == hasBars) return
        hasBars = on
        page.animate().cancel()
        if (on) {
            page.visibility = View.VISIBLE
            page.animate().alpha(1f).setDuration(150).withEndAction(null)
        } else {
            page.animate().alpha(0f).setDuration(150).withEndAction { page.visibility = View.INVISIBLE }
        }
        host.onViewerBars()
    }

    private fun step(by: Int) {
        val next = index + by
        if (next < 0 || next >= media.size) return
        index = next
        showCurrent()
    }

    private fun showCurrent() {
        val item = media[index]
        video?.stopPlayback()
        video = null
        stage.removeAllViews()
        counter.text = if (media.size > 1) context.getString(R.string.of_count, index + 1, media.size) else ""
        hint.setText(if (media.size > 1) R.string.swipe_hint else R.string.zoom_hint)
        hint.visibility = if (item.isVideo && media.size == 1) View.INVISIBLE else View.VISIBLE
        edit.visibility = if (item.isVideo) View.GONE else View.VISIBLE
        copy.visibility = edit.visibility
        dots.removeAllViews()
        if (media.size in 2..10) {
            for (i in media.indices) {
                val dot = View(context).apply { background = android.graphics.drawable.GradientDrawable().apply { shape = android.graphics.drawable.GradientDrawable.OVAL; setColor(if (i == index) -1 else 0x55FFFFFF) } }
                dots.addView(dot, params(context.dp(8), context.dp(8)).apply { marginStart = context.dp(6); marginEnd = context.dp(6) })
            }
        }
        if (item.isVideo) showVideo(item) else showPicture(item)
    }

    private fun showPicture(item: Media) {
        val picture = ZoomImageView(context, ::step)
        picture.contentDescription = item.name
        picture.setOnClickListener { showBars(!hasBars) }
        stage.addView(picture, FrameLayout.LayoutParams(MATCH, MATCH))
        // The thumbnail at once, then the picture itself.
        host.pictures.thumb(item, picture) {
            if (it == null) host.toast(R.string.image_failed) else host.pictures.sharpen(item, picture)
        }
    }

    private fun showVideo(item: Media) {
        val player = VideoView(context)
        video = player
        stage.addView(player, FrameLayout.LayoutParams(MATCH, MATCH, Gravity.CENTER))
        // The buttons come and go with the player's own.
        val controls = object : MediaController(context) {
            override fun show(timeout: Int) {
                super.show(timeout)
                if (video === player) showBars(true)
            }

            override fun hide() {
                super.hide()
                if (video === player) showBars(false)
            }
        }
        controls.setAnchorView(middle)
        // Until it plays a tap does nothing: the way out stays in sight.
        showBars(true)
        if (media.size > 1) controls.setPrevNextListeners({ step(1) }, { step(-1) })
        player.setMediaController(controls)
        val address = host.api.url(item.address)
        player.setVideoURI(Uri.parse(address), if (host.api.isPaired(address)) mapOf("Cookie" to host.api.cookie) else emptyMap())
        player.setOnPreparedListener {
            player.start()
            controls.show()
        }
        player.setOnErrorListener { _, _, _ ->
            host.toast(R.string.video_failed)
            true
        }
    }
}
