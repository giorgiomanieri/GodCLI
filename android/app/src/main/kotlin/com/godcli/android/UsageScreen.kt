package com.godcli.android

import android.content.Context
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.view.View
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import java.io.IOException
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import java.util.concurrent.Executor

/** The plan limits of Claude Code and Codex: how much is used and when it starts again. */
class UsageScreen(private val context: Context, private val api: Api, private val worker: Executor, private val close: () -> Unit) {
    private val main = Handler(Looper.getMainLooper())
    private val cards = context.column()

    val view: View = run {
        val header = context.row(
            context.iconButton(R.drawable.ic_back, R.string.back) { close() },
            context.label(context.getString(R.string.usage), 16f, R.color.text, true).margins(left = 6),
        )
        header.setPadding(context.dp(6), context.dp(2), context.dp(14), context.dp(2))
        cards.pad(16, 14)
        context.column(
            header,
            View(context).apply { setBackgroundColor(context.getColor(R.color.border)) }.sized(MATCH, context.dp(1)),
            ScrollView(context).apply { addView(cards) }.sized(MATCH, 0, 1f),
        ).apply {
            setBackgroundColor(context.getColor(R.color.background))
            isClickable = true
        }
    }

    init {
        load("claude", "Claude Code", R.color.claude)
        load("codex", "Codex", R.color.codex)
    }

    private fun load(provider: String, name: String, color: Int) {
        val title = context.row(
            View(context).apply {
                background = GradientDrawable().apply {
                    shape = GradientDrawable.OVAL
                    setColor(context.getColor(color))
                }
                layoutParams = params(context.dp(9), context.dp(9))
            },
            context.label(name, 16f, R.color.text, true).margins(left = 9),
            View(context).sized(0, 1, 1f),
        )
        val plan = context.label("", 12f, R.color.text_muted)
        title.addView(plan)
        val body = context.column(context.label(context.getString(R.string.loading), 13f, R.color.text_muted).margins(top = 12))
        val card = context.column(title, body)
        card.background = context.box(R.color.surface, 16f, R.color.border)
        card.pad(16, 16)
        cards.addView(card, params().apply { bottomMargin = context.dp(14) })
        worker.execute {
            val usage = try {
                api.usage(provider)
            } catch (_: IOException) {
                null
            }
            main.post {
                plan.text = usage?.plan?.replaceFirstChar { it.uppercase() }.orEmpty()
                body.removeAllViews()
                fill(body, usage)
            }
        }
    }

    private fun fill(body: LinearLayout, usage: Usage?) {
        fun note(text: Int) = body.addView(context.label(context.getString(text), 13f, R.color.text_muted).margins(top = 12))
        if (usage == null) {
            note(R.string.usage_error)
            return
        }
        if (usage.status != "ok") {
            note(
                when (usage.status) {
                    "signedOut" -> R.string.usage_signed_out
                    "expired" -> R.string.usage_expired
                    "refused", "setupToken" -> R.string.usage_unavailable
                    "noData" -> R.string.usage_no_data
                    else -> R.string.usage_error
                },
            )
        } else if (usage.stale) {
            note(R.string.usage_stale)
        }
        for (window in usage.windows) body.addView(limit(window).margins(top = 14))
    }

    private fun limit(window: UsageWindow): View {
        val name = when {
            window.kind == "session" -> context.getString(R.string.usage_session)
            window.kind == "weekly" && window.model.isNotEmpty() -> context.getString(R.string.usage_week_model, window.model)
            window.kind == "weekly" -> context.getString(R.string.usage_week)
            else -> context.getString(R.string.usage_hours, Math.round(window.windowMinutes / 60.0).toInt())
        }
        val percent = Math.round(window.usedPercent).toInt()
        val head = context.row(context.label(name, 14f).sized(0, WRAP, 1f), context.label("$percent%", 14f, R.color.text, true))
        val bar = FrameLayout(context).apply {
            background = context.box(R.color.surface_3, 9f)
            clipToOutline = true
        }
        val used = View(context).apply {
            setBackgroundColor(context.getColor(if (percent >= 90) R.color.danger else if (percent >= 75) R.color.warning else R.color.accent))
            pivotX = 0f
            scaleX = (window.usedPercent / 100).toFloat().coerceIn(0f, 1f)
        }
        bar.addView(used, FrameLayout.LayoutParams(MATCH, MATCH))
        val reset = when {
            window.passed -> context.getString(R.string.reset_passed)
            else -> when (val at = resetTime(window.resetsAt, Instant.now(), ZoneId.systemDefault(), Locale.getDefault())) {
                null -> context.getString(R.string.reset_unknown)
                is ResetTime.Minutes -> context.getString(R.string.resets_minutes, at.count)
                is ResetTime.Hours -> context.getString(R.string.resets_hours, at.count)
                is ResetTime.At -> context.getString(R.string.resets_at, at.text)
            }
        }
        return context.column(head, bar.sized(MATCH, context.dp(7)).margins(top = 6, bottom = 4), context.label(reset, 12f, R.color.text_muted))
    }
}
