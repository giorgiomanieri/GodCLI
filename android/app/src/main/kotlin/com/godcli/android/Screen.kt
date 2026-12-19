package com.godcli.android

import android.graphics.Color
import android.view.View
import android.view.Window
import androidx.core.graphics.ColorUtils
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat

/** Keeps a screen's content clear of the system bars, the camera's cutout and the keyboard. */
fun keepClearOfSystem(root: View) {
    ViewCompat.setOnApplyWindowInsetsListener(root) { view, insets ->
        val edges = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout() or WindowInsetsCompat.Type.ime())
        view.setPadding(edges.left, edges.top, edges.right, edges.bottom)
        WindowInsetsCompat.CONSUMED
    }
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
