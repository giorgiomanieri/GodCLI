package com.godcli.android

import android.graphics.Color
import android.os.Build
import android.view.View
import android.view.Window
import android.view.WindowManager
import androidx.core.graphics.ColorUtils
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat

/**
 * Keeps a screen's content clear of the system bars, the camera's cutout and the keyboard. While [fills]
 * takes the room they need, also when they are hidden, and answers true, the content fills the screen.
 */
fun keepClearOfSystem(root: View, fills: (Insets) -> Boolean = { false }) {
    ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
        if (fills(insets.getInsetsIgnoringVisibility(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout()))) {
            view.setPadding(0, 0, 0, 0)
            return@setOnApplyWindowInsetsListener WindowInsetsCompat.CONSUMED
        }
        val edges = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
        view.setPadding(edges.left, edges.top, edges.right, edges.bottom)
        WindowInsetsCompat.CONSUMED
    }
}

/** Lets a window's content lie under the system bars and the camera; [hidesBars] takes the bars away until a swipe from the edge. */
fun fillScreen(window: Window, root: View, fills: Boolean, hidesBars: Boolean) {
    // From Android 15 on it always does.
    if (Build.VERSION.SDK_INT < 35) {
        WindowCompat.setDecorFitsSystemWindows(window, !fills)
        if (Build.VERSION.SDK_INT >= 28) {
            window.attributes = window.attributes.apply {
                layoutInDisplayCutoutMode = if (fills) WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES else WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_DEFAULT
            }
        }
    }
    // No veil of the system's behind its buttons: the picture brings its own shade.
    if (Build.VERSION.SDK_INT >= 29) window.isNavigationBarContrastEnforced = !fills
    WindowCompat.getInsetsController(window, root).run {
        systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        if (hidesBars) hide(WindowInsetsCompat.Type.systemBars()) else show(WindowInsetsCompat.Type.systemBars())
    }
    ViewCompat.requestApplyInsets(root)
}

/** Colours the system bars as what is under them. */
fun colorBars(window: Window, root: View, color: Int) {
    root.setBackgroundColor(color)
    val isLight = ColorUtils.calculateLuminance(ColorUtils.setAlphaComponent(color, 255)) > 0.5 && Color.alpha(color) > 0
    WindowCompat.getInsetsController(window, root).run {
        isAppearanceLightStatusBars = isLight
        isAppearanceLightNavigationBars = isLight
    }
}
