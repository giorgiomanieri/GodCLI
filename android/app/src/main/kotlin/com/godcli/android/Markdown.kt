package com.godcli.android

import android.annotation.SuppressLint
import android.content.Context
import android.text.Spanned
import android.text.style.ClickableSpan
import android.view.MotionEvent
import android.view.View
import android.widget.TextView
import io.noties.markwon.AbstractMarkwonPlugin
import io.noties.markwon.LinkResolver
import io.noties.markwon.Markwon
import io.noties.markwon.MarkwonConfiguration
import io.noties.markwon.core.MarkwonTheme
import io.noties.markwon.ext.strikethrough.StrikethroughPlugin
import io.noties.markwon.ext.tables.TablePlugin
import io.noties.markwon.linkify.LinkifyPlugin

private val IMAGE = Regex("""!\[([^\]\n]*)]\((<[^>\n]+>|[^)\s]+)\)""")

/** A picture written in markdown becomes a link to it: the chat shows pictures as thumbnails of their own. */
fun imagesAsLinks(markdown: String): String = IMAGE.replace(markdown) { match ->
    "[🖼 ${match.groupValues[1].ifEmpty { baseName(match.groupValues[2].trim('<', '>')) }}](${match.groupValues[2]})"
}

/** The messages' markdown; [openLink] gets the address of a tapped link as written. */
class MarkdownText(private val context: Context, openLink: (String) -> Unit) {
    private val markwon = Markwon.builder(context)
        .usePlugin(StrikethroughPlugin.create())
        .usePlugin(TablePlugin.create(context))
        .usePlugin(LinkifyPlugin.create())
        .usePlugin(object : AbstractMarkwonPlugin() {
            override fun configureTheme(builder: MarkwonTheme.Builder) {
                builder.linkColor(context.getColor(R.color.accent))
                    .codeBackgroundColor(context.getColor(R.color.surface_2))
                    .codeBlockBackgroundColor(context.getColor(R.color.surface_2))
                    .codeTextColor(context.getColor(R.color.text))
                    .codeBlockTextColor(context.getColor(R.color.text))
                    .headingBreakHeight(0)
                    .headingTextSizeMultipliers(floatArrayOf(1.35f, 1.2f, 1.1f, 1f, 1f, 1f))
            }

            override fun configureConfiguration(builder: MarkwonConfiguration.Builder) {
                builder.linkResolver(LinkResolver { _, link -> openLink(link) })
            }
        })
        .build()

    fun show(view: TextView, markdown: String) {
        markwon.setMarkdown(view, imagesAsLinks(markdown))
        view.movementMethod = null
    }
}

/**
 * A tap on a link of the text opens it; anywhere else calls [onTap]; holding calls [onHold].
 */
@SuppressLint("ClickableViewAccessibility")
fun TextView.tappable(onTap: () -> Unit, onHold: () -> Unit) {
    setOnClickListener { onTap() }
    setOnLongClickListener {
        onHold()
        true
    }
    setOnTouchListener { view, event ->
        if (event.actionMasked != MotionEvent.ACTION_UP || event.eventTime - event.downTime > 400) return@setOnTouchListener false
        val link = linkAt(view as TextView, event) ?: return@setOnTouchListener false
        // Not a tap on the message as well.
        view.cancelLongPress()
        view.isPressed = false
        link.onClick(view)
        true
    }
}

private fun linkAt(view: TextView, event: MotionEvent): ClickableSpan? {
    val text = view.text as? Spanned ?: return null
    val layout = view.layout ?: return null
    val x = event.x.toInt() - view.totalPaddingLeft + view.scrollX
    val y = event.y.toInt() - view.totalPaddingTop + view.scrollY
    if (y < 0 || y > layout.height) return null
    val line = layout.getLineForVertical(y)
    if (x < layout.getLineLeft(line) || x > layout.getLineRight(line)) return null
    val offset = layout.getOffsetForHorizontal(line, x.toFloat())
    return text.getSpans(offset, offset, ClickableSpan::class.java).firstOrNull()
}
