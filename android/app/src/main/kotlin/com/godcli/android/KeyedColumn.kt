package com.godcli.android

import android.view.View
import android.view.ViewGroup
import android.widget.LinearLayout

/** One row of the chat: built again only when [signature] changes. */
class Row(val key: String, val signature: Any, val build: () -> View)

/** Keeps the views of what did not change, so nothing loads again or loses the keyboard. */
class KeyedColumn(private val column: LinearLayout) {
    private var views = HashMap<String, Pair<Any, View>>()

    fun render(rows: List<Row>) {
        val next = HashMap<String, Pair<Any, View>>()
        val list = rows.map { row ->
            val old = views[row.key]
            val view = if (old != null && old.first == row.signature) old.second else row.build()
            next[row.key] = row.signature to view
            view
        }
        val kept = list.toHashSet()
        for (i in column.childCount - 1 downTo 0) if (column.getChildAt(i) !in kept) column.removeViewAt(i)
        list.forEachIndexed { i, view ->
            if (column.getChildAt(i) !== view) {
                (view.parent as ViewGroup?)?.removeView(view)
                column.addView(view, i)
            }
        }
        views = next
    }

    fun clear() {
        views.clear()
        column.removeAllViews()
    }
}
