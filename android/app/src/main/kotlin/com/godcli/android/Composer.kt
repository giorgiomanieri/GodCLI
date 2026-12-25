package com.godcli.android

import android.content.Context
import android.content.res.ColorStateList
import android.text.Editable
import android.text.InputType
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.HorizontalScrollView
import android.widget.ImageButton
import android.widget.ImageView
import android.widget.ProgressBar

/** The bar of the message: +, the text, stop while it works, send; the attachments above. */
class Composer(
    private val context: Context,
    private val attachments: Attachments,
    private val host: Host,
) {
    interface Host {
        fun chooseAttachment()

        fun editAttachment(item: Attachment)

        fun send(text: String, assets: List<Asset>)

        fun stop()

        fun dictate()
    }

    private var isWorking = false
    private var hasSession = false

    private val strip = context.row()
    private val stripScroll = HorizontalScrollView(context).apply {
        addView(strip)
        isHorizontalScrollBarEnabled = false
        visibility = View.GONE
        setPadding(context.dp(10), context.dp(8), context.dp(10), 0)
        clipToPadding = false
    }
    val input = EditText(context).apply {
        setHint(R.string.message_hint)
        textSize = 15f
        setTextColor(context.getColor(R.color.text))
        setHintTextColor(context.getColor(R.color.text_muted))
        background = context.box(R.color.surface_2, 22f, R.color.border)
        setPadding(context.dp(16), context.dp(10), context.dp(16), context.dp(10))
        minHeight = context.dp(44)
        maxLines = 6
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES or InputType.TYPE_TEXT_FLAG_AUTO_CORRECT
    }
    private val attach = round(R.drawable.ic_plus, R.string.attach) { host.chooseAttachment() }
    private val mic = round(R.drawable.ic_mic, R.string.dictate) { host.dictate() }
    private val stop: View = FrameLayout(context).apply {
        background = context.pressable(context.box(R.color.surface_3, 22f), 22f)
        addView(View(context).apply { background = context.box(R.color.danger, 3f) }, FrameLayout.LayoutParams(context.dp(14), context.dp(14), Gravity.CENTER))
        contentDescription = context.getString(R.string.stop)
        isClickable = true
        isFocusable = true
        setOnClickListener { host.stop() }
    }
    private val send = round(R.drawable.ic_send, R.string.send) { submit() }

    val view: View

    init {
        val bar = context.row()
        bar.gravity = Gravity.BOTTOM
        bar.addView(attach, params(context.dp(44), context.dp(44)))
        bar.addView(input, params(0, WRAP, 1f).apply { marginStart = context.dp(8) })
        bar.addView(mic, params(context.dp(44), context.dp(44)).apply { marginStart = context.dp(8) })
        bar.addView(stop, params(context.dp(44), context.dp(44)).apply { marginStart = context.dp(8) })
        bar.addView(send, params(context.dp(44), context.dp(44)).apply { marginStart = context.dp(8) })
        bar.setPadding(context.dp(10), context.dp(8), context.dp(10), context.dp(12))
        view = context.column(stripScroll, bar)
        input.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) = Unit
            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) = Unit
            override fun afterTextChanged(s: Editable?) = paint()
        })
        update(false, false)
    }

    private fun round(icon: Int, description: Int, onClick: () -> Unit): ImageButton = ImageButton(context).apply {
        setImageResource(icon)
        scaleType = ImageView.ScaleType.CENTER
        imageTintList = ColorStateList.valueOf(context.getColor(R.color.text_2))
        background = context.pressable(context.box(R.color.surface_2, 22f), 22f)
        contentDescription = context.getString(description)
        setOnClickListener { onClick() }
    }

    fun update(hasSession: Boolean, isWorking: Boolean) {
        this.hasSession = hasSession
        this.isWorking = isWorking
        view.visibility = if (hasSession) View.VISIBLE else View.GONE
        stop.visibility = if (isWorking) View.VISIBLE else View.GONE
        paint()
    }

    /** What was said goes after what is already written. */
    fun addSpoken(text: String) {
        val now = input.text.toString()
        input.append(if (now.isEmpty() || now.last().isWhitespace()) text else " $text")
        input.setSelection(input.text.length)
    }

    private fun canSend() = hasSession && !attachments.isUploading && (input.text.isNotBlank() || attachments.items.isNotEmpty())

    private fun paint() {
        val can = canSend()
        send.isEnabled = can
        send.background = context.pressable(context.box(if (can) R.color.accent else R.color.surface_3, 22f), 22f)
        send.imageTintList = ColorStateList.valueOf(context.getColor(if (can) R.color.on_accent else R.color.text_muted))
    }

    private fun submit() {
        if (!canSend()) return
        val text = input.text.toString().trim()
        val assets = attachments.assets
        input.text.clear()
        attachments.clear()
        host.send(text, assets)
    }

    /** The attachments, each with its ✕; a picture opens in the editor. */
    fun showAttachments() {
        strip.removeAllViews()
        for (item in attachments.items) {
            val tile = FrameLayout(context)
            tile.background = context.box(R.color.surface_2, 12f)
            tile.clipToOutline = true
            val isPicture = item.preview != null
            if (isPicture) {
                tile.addView(
                    ImageView(context).apply {
                        setImageBitmap(item.preview)
                        scaleType = ImageView.ScaleType.CENTER_CROP
                    },
                    FrameLayout.LayoutParams(MATCH, MATCH),
                )
                if (item.isVideo) {
                    tile.addView(
                        ImageView(context).apply { setImageResource(R.drawable.ic_play) },
                        FrameLayout.LayoutParams(context.dp(24), context.dp(24), Gravity.CENTER),
                    )
                }
            } else {
                val name = context.label(item.name, 13f).apply {
                    maxWidth = context.dp(140)
                    isSingleLine = true
                    ellipsize = android.text.TextUtils.TruncateAt.MIDDLE
                }
                val icon = ImageView(context).apply {
                    setImageResource(R.drawable.ic_file)
                    imageTintList = ColorStateList.valueOf(context.getColor(R.color.text_2))
                }
                val line = context.row(icon.sized(context.dp(18), context.dp(18)), name.margins(left = 6))
                line.setPadding(context.dp(12), 0, context.dp(36), 0)
                tile.addView(line, FrameLayout.LayoutParams(WRAP, MATCH))
            }
            tile.contentDescription = item.name
            tile.setOnClickListener { if (item.isImage && item.bytes != null) host.editAttachment(item) }
            if (item.asset == null) {
                tile.addView(ProgressBar(context), FrameLayout.LayoutParams(context.dp(28), context.dp(28), Gravity.CENTER))
            }
            val remove = context.iconButton(R.drawable.ic_close, R.string.remove, R.color.white, 26) { attachments.remove(item) }
            remove.background = context.pressable(context.box(R.color.scrim, 13f), 13f)
            remove.setPadding(context.dp(5), context.dp(5), context.dp(5), context.dp(5))
            remove.scaleType = ImageView.ScaleType.FIT_CENTER
            tile.addView(remove, FrameLayout.LayoutParams(context.dp(26), context.dp(26), Gravity.TOP or Gravity.END).apply { setMargins(0, context.dp(2), context.dp(2), 0) })
            strip.addView(tile, params(if (isPicture) context.dp(72) else WRAP, context.dp(72)).apply { marginEnd = context.dp(10) })
        }
        stripScroll.visibility = if (attachments.items.isEmpty()) View.GONE else View.VISIBLE
        paint()
    }
}
