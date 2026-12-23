package com.godcli.android

import android.animation.ValueAnimator
import android.content.Context
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Typeface
import android.graphics.drawable.Drawable
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.RippleDrawable
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.fragment.app.FragmentActivity

/* The pieces the screens are built from, with the sizes of the approved drawings. */

const val MATCH = ViewGroup.LayoutParams.MATCH_PARENT
const val WRAP = ViewGroup.LayoutParams.WRAP_CONTENT

fun Context.dp(value: Int): Int = dp(value.toFloat())

fun Context.dp(value: Float): Int = TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value, resources.displayMetrics).toInt()

/** A filled, rounded background; with [border], outlined too. */
fun Context.box(color: Int, radius: Float, border: Int = 0): GradientDrawable = GradientDrawable().apply {
    setColor(getColor(color))
    cornerRadius = dp(radius).toFloat()
    if (border != 0) setStroke(dp(1), getColor(border))
}

/** The same, answering the touch. */
fun Context.pressable(content: Drawable?, radius: Float = 10f): Drawable {
    val mask = GradientDrawable().apply {
        setColor(-1)
        cornerRadius = dp(radius).toFloat()
    }
    return RippleDrawable(ColorStateList.valueOf(0x22808080), content, mask)
}

fun Context.label(text: CharSequence = "", size: Float = 15f, color: Int = R.color.text, bold: Boolean = false): TextView = TextView(this).apply {
    this.text = text
    textSize = size
    setTextColor(getColor(color))
    if (bold) typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
}

fun Context.column(vararg children: View): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.VERTICAL
    children.forEach(::addView)
}

fun Context.row(vararg children: View): LinearLayout = LinearLayout(this).apply {
    orientation = LinearLayout.HORIZONTAL
    gravity = Gravity.CENTER_VERTICAL
    children.forEach(::addView)
}

fun params(width: Int = MATCH, height: Int = WRAP, weight: Float = 0f) = LinearLayout.LayoutParams(width, height, weight)

fun <T : View> T.margins(left: Int = 0, top: Int = 0, right: Int = 0, bottom: Int = 0): T = apply {
    val old = layoutParams as? ViewGroup.MarginLayoutParams ?: params()
    old.setMargins(context.dp(left), context.dp(top), context.dp(right), context.dp(bottom))
    layoutParams = old
}

fun <T : View> T.sized(width: Int, height: Int = WRAP, weight: Float = 0f): T = apply { layoutParams = params(width, height, weight) }

fun View.pad(horizontal: Int, vertical: Int) = setPadding(context.dp(horizontal), context.dp(vertical), context.dp(horizontal), context.dp(vertical))

/** A button that is only its picture. */
fun Context.iconButton(icon: Int, description: Int, color: Int = R.color.text, size: Int = 44, onClick: () -> Unit): ImageButton =
    ImageButton(this).apply {
        setImageResource(icon)
        imageTintList = ColorStateList.valueOf(getColor(color))
        scaleType = ImageView.ScaleType.CENTER
        background = pressable(null, size / 2f)
        contentDescription = getString(description)
        layoutParams = params(dp(size), dp(size))
        setOnClickListener { onClick() }
    }

/** A wide, rounded button of the cards and sheets. */
fun Context.pill(text: CharSequence, isPrimary: Boolean, onClick: () -> Unit): TextView =
    label(text, 15f, if (isPrimary) R.color.on_accent else R.color.text, isPrimary).apply {
        gravity = Gravity.CENTER
        minHeight = dp(44)
        pad(14, 8)
        background = pressable(box(if (isPrimary) R.color.accent else R.color.surface_3, 22f), 22f)
        isClickable = true
        isFocusable = true
        setOnClickListener { onClick() }
    }

/** Greys a button out. */
fun View.able(isAble: Boolean) {
    isEnabled = isAble
    alpha = if (isAble) 1f else 0.45f
}

/** The dot beside a session: violet and orange blink. */
class LightView(context: Context) : View(context) {
    private val paint = Paint(Paint.ANTI_ALIAS_FLAG)
    private var animator: ValueAnimator? = null
    private var glow = 1f

    var light = Light.OFF
        set(value) {
            field = value
            contentDescription = context.getString(
                when (value) {
                    Light.WORKING -> R.string.state_working
                    Light.WAITING -> R.string.state_waiting
                    Light.READY -> R.string.state_ready
                    Light.OFF -> R.string.state_off
                },
            )
            blink(isShown && (value == Light.WORKING || value == Light.WAITING))
            invalidate()
        }

    init {
        layoutParams = params(context.dp(16), context.dp(16))
        light = Light.OFF
    }

    private fun blink(isOn: Boolean) {
        if (!isOn) {
            animator?.cancel()
            animator = null
            glow = 1f
        } else if (animator == null) {
            animator = ValueAnimator.ofFloat(1f, 0.3f).apply {
                duration = 700
                repeatMode = ValueAnimator.REVERSE
                repeatCount = ValueAnimator.INFINITE
                addUpdateListener {
                    glow = it.animatedValue as Float
                    invalidate()
                }
                start()
            }
        }
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        blink(light == Light.WORKING || light == Light.WAITING)
    }

    override fun onDetachedFromWindow() {
        blink(false)
        super.onDetachedFromWindow()
    }

    override fun onDraw(canvas: Canvas) {
        val (color, halo) = when (light) {
            Light.WORKING -> R.color.accent to R.color.accent_soft
            Light.WAITING -> R.color.warning to R.color.warning_soft
            Light.READY -> R.color.success to 0
            Light.OFF -> R.color.border_strong to 0
        }
        val x = width / 2f
        val y = height / 2f
        if (halo != 0) {
            paint.color = context.getColor(halo)
            paint.alpha = (255 * glow).toInt()
            canvas.drawCircle(x, y, context.dp(8f).toFloat(), paint)
        }
        paint.color = context.getColor(color)
        paint.alpha = (255 * glow).toInt()
        canvas.drawCircle(x, y, context.dp(4f).toFloat(), paint)
    }
}

/** System, light or dark: what the settings choose for this app alone. */
object Look {
    const val SYSTEM = "system"
    const val LIGHT = "light"
    const val DARK = "dark"

    fun load(context: Context): String = context.getSharedPreferences("look", Context.MODE_PRIVATE).getString("mode", SYSTEM) ?: SYSTEM

    fun save(context: Context, mode: String) = context.getSharedPreferences("look", Context.MODE_PRIVATE).edit().putString("mode", mode).apply()
}

/** Every screen of the app, drawn in the chosen look. */
open class LookActivity : FragmentActivity() {
    private var look = Look.SYSTEM

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(newBase)
        look = Look.load(newBase)
        if (look == Look.SYSTEM) return
        applyOverrideConfiguration(
            Configuration().apply {
                // Only the night mode is taken over: the rest follows the phone.
                fontScale = 0f
                uiMode = if (look == Look.DARK) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            },
        )
    }

    override fun onStart() {
        super.onStart()
        // Changed in the settings while this screen waited behind them.
        if (Look.load(this) != look) recreate()
    }
}
