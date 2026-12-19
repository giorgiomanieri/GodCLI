package com.godcli.android

import android.app.Activity
import android.graphics.Color
import android.view.View
import android.view.ViewGroup
import android.webkit.WebChromeClient
import android.widget.FrameLayout
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat

/**
 * A video the page puts in full screen. The WebView only hands over the view to
 * show; without a place for it the full screen button of a video does nothing.
 * It goes over the whole window, with the system bars hidden until a swipe.
 */
class VideoFullScreen(private val activity: Activity) {
    private var shown: View? = null
    private var onHidden: WebChromeClient.CustomViewCallback? = null

    val isShown: Boolean get() = shown != null

    fun show(view: View, callback: WebChromeClient.CustomViewCallback) {
        if (shown != null) {
            callback.onCustomViewHidden()
            return
        }
        shown = view
        onHidden = callback
        view.setBackgroundColor(Color.BLACK)
        decor().addView(view, FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        bars().run {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            hide(WindowInsetsCompat.Type.systemBars())
        }
    }

    /** From the page leaving full screen, or from the back button. */
    fun hide() {
        val view = shown ?: return
        shown = null
        decor().removeView(view)
        bars().show(WindowInsetsCompat.Type.systemBars())
        onHidden?.onCustomViewHidden()
        onHidden = null
    }

    private fun decor() = activity.window.decorView as ViewGroup

    private fun bars() = WindowCompat.getInsetsController(activity.window, activity.window.decorView)
}
