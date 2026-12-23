package com.godcli.android

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.View
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView

/** A panel from the bottom over a shade; a tap outside closes it. */
class Sheet(private val context: Context, private val parent: FrameLayout) {
    private var view: View? = null

    val isShown get() = view != null

    fun show(content: View) {
        close()
        val panel = ScrollView(context).apply {
            addView(content)
            background = GradientDrawable().apply {
                setColor(context.getColor(R.color.surface))
                val radius = context.dp(20).toFloat()
                cornerRadii = floatArrayOf(radius, radius, radius, radius, 0f, 0f, 0f, 0f)
            }
            isClickable = true
            setPadding(context.dp(8), context.dp(12), context.dp(8), context.dp(12))
        }
        view = FrameLayout(context).apply {
            setBackgroundColor(context.getColor(R.color.scrim))
            isClickable = true
            setOnClickListener { close() }
            addView(panel, FrameLayout.LayoutParams(MATCH, WRAP, Gravity.BOTTOM).apply { topMargin = context.dp(48) })
        }
        parent.addView(view, FrameLayout.LayoutParams(MATCH, MATCH))
    }

    fun close(): Boolean {
        val shown = view ?: return false
        view = null
        parent.removeView(shown)
        return true
    }
}

/** A line of a sheet: a picture and what it does. */
fun Context.sheetItem(icon: Int, text: CharSequence, onClick: () -> Unit): LinearLayout {
    val picture = ImageView(this).apply {
        setImageResource(icon)
        imageTintList = ColorStateList.valueOf(getColor(R.color.text_2))
    }
    return row(picture.sized(dp(22), dp(22)), label(text, 15.5f).margins(left = 14)).apply {
        background = pressable(null)
        pad(12, 0)
        minimumHeight = dp(50)
        isClickable = true
        isFocusable = true
        setOnClickListener { onClick() }
        layoutParams = params()
    }
}
