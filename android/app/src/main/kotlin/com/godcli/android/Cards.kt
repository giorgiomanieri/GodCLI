package com.godcli.android

import android.text.Editable
import android.text.InputType
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import org.json.JSONObject

/*
 * The boxes of the chat: questions, permissions, plans, terminal questions and
 * the questions already answered.
 */

/** What a card asks of the screen around it. */
interface CardHost {
    val context: android.content.Context
    val pictures: Pictures
    val markdown: MarkdownText

    fun openMedia(media: List<Media>, index: Int)

    fun openLink(link: String)

    fun copy(text: String)
}

fun providerName(provider: String) = when (provider) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "cursor" -> "Cursor"
    "opencode" -> "OpenCode"
    "ollama" -> "Ollama"
    else -> provider.uppercase()
}

private fun CardHost.card(vararg children: View): LinearLayout = context.column(*children).apply {
    background = context.box(R.color.surface, 16f, R.color.border)
    pad(14, 14)
}

private fun CardHost.kicker(text: CharSequence, color: Int = R.color.warning) = context.label(text, 12f, color, true)

private fun CardHost.title(text: CharSequence) = context.label(text, 16f, R.color.text, true).margins(top = 8).apply { setLineSpacing(0f, 1.15f) }

private fun CardHost.muted(text: CharSequence) = context.label(text, 13.5f, R.color.text_muted).margins(top = 6)

private fun CardHost.buttons(vararg list: View): LinearLayout = context.row().apply {
    list.forEachIndexed { index, button ->
        addView(button, params(0, WRAP, 1f).apply { if (index > 0) marginStart = context.dp(10) })
    }
}.margins(top = 12)

private fun CardHost.field(hint: Int, value: String = "", onText: (String) -> Unit): EditText = EditText(context).apply {
    setHint(hint)
    setText(value)
    textSize = 14.5f
    setTextColor(context.getColor(R.color.text))
    setHintTextColor(context.getColor(R.color.text_muted))
    background = context.box(R.color.surface, 12f, R.color.border)
    pad(12, 10)
    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES
    maxLines = 6
    addTextChangedListener(object : TextWatcher {
        override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) = Unit
        override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) = Unit
        override fun afterTextChanged(s: Editable?) = onText(s?.toString().orEmpty())
    })
}

/** An option of a question: its label and what it means. */
private fun CardHost.option(option: Option, onClick: () -> Unit): LinearLayout {
    val box = context.column(context.label(questionDisplayText(option.label), 15f, R.color.text, true))
    if (option.description.isNotEmpty()) box.addView(context.label(questionDisplayText(option.description), 13.5f, R.color.text_muted))
    box.pad(12, 9)
    box.isClickable = true
    box.isFocusable = true
    box.setOnClickListener { onClick() }
    return box.margins(top = 8)
}

private fun CardHost.paint(box: View, isSelected: Boolean) {
    box.background = context.pressable(context.box(if (isSelected) R.color.accent_soft else R.color.surface, 12f, if (isSelected) R.color.accent else R.color.border), 12f)
    box.isSelected = isSelected
}

/** Large thumbnails side by side; a video shows a frame and a play mark. */
fun CardHost.mediaGrid(media: List<Media>, height: Int): View {
    val grid = context.column()
    media.chunked(2).forEachIndexed { rowIndex, pair ->
        val line = context.row()
        pair.forEachIndexed { i, item ->
            val index = rowIndex * 2 + i
            line.addView(mediaTile(item) { openMedia(media, index) }, params(0, context.dp(if (media.size == 1) height + 40 else height), 1f).apply { if (i > 0) marginStart = context.dp(10) })
        }
        grid.addView(line, params().apply { if (rowIndex > 0) topMargin = context.dp(10) })
    }
    return grid
}

fun CardHost.mediaTile(item: Media, onClick: () -> Unit): FrameLayout = FrameLayout(context).apply {
    background = context.box(R.color.surface_2, 12f)
    clipToOutline = true
    contentDescription = item.name.ifEmpty { context.getString(if (item.isVideo) R.string.video else R.string.image) }
    val picture = ImageView(context).apply { scaleType = ImageView.ScaleType.CENTER_CROP }
    addView(picture, FrameLayout.LayoutParams(MATCH, MATCH))
    var duration: TextView? = null
    if (item.isVideo) {
        val play = ImageView(context).apply {
            setImageResource(R.drawable.ic_play)
            scaleType = ImageView.ScaleType.CENTER
            background = context.box(R.color.scrim, 28f)
        }
        addView(play, FrameLayout.LayoutParams(context.dp(56), context.dp(56), Gravity.CENTER))
        duration = context.label("", 12f, R.color.white).apply {
            background = context.box(R.color.scrim, 6f)
            pad(6, 2)
            visibility = View.GONE
        }
        addView(duration, FrameLayout.LayoutParams(WRAP, WRAP, Gravity.END or Gravity.BOTTOM).apply { setMargins(context.dp(8), context.dp(8), context.dp(8), context.dp(8)) })
    }
    pictures.thumb(item, picture) { thumb ->
        val ms = thumb?.durationMs ?: 0
        if (ms > 0) {
            duration?.text = "%d:%02d".format(ms / 60_000, ms / 1000 % 60)
            duration?.visibility = View.VISIBLE
        }
    }
    isClickable = true
    isFocusable = true
    setOnClickListener { onClick() }
}

/** The files a question names, served only while the session names them (GET /api/question-images). */
fun questionMedia(provider: String, sessionId: String, paths: List<String>): List<Media> = paths.map {
    Media(
        "/api/question-images?provider=${encode(provider)}&sessionId=${encode(sessionId)}&path=${encode(it)}",
        baseName(it),
        kindOf(it) == FileKind.VIDEO,
    )
}

/** AskUserQuestion, one question at a time. */
fun CardHost.questionCard(request: PermissionRequest, draft: QuestionDraft, isBusy: Boolean, redraw: () -> Unit, submit: (JSONObject) -> Unit): View {
    val index = draft.index.coerceIn(0, draft.questions.size - 1)
    val question = draft.questions[index]
    val total = draft.questions.size
    val card = card(kicker(if (total > 1) context.getString(R.string.question_n_of, index + 1, total) else context.getString(R.string.question)))
    card.addView(title(questionDisplayText(question.question)))
    if (question.multiSelect) card.addView(muted(context.getString(R.string.multi_hint)))
    val images = questionImagesAt(draft.questions, index)
    if (images.isNotEmpty()) {
        card.addView(mediaGrid(questionMedia(request.provider, request.sessionId, images), 170).margins(top = 10))
        card.addView(muted(context.getString(R.string.tap_image)))
    }
    val boxes = mutableListOf<Pair<View, String>>()
    var other: EditText? = null
    var forward: View? = null
    fun refresh() {
        boxes.forEach { (box, label) -> paint(box, draft.isChosen(index, label)) }
        other?.background = context.box(
            if (draft.otherText(index).isNotBlank()) R.color.accent_soft else R.color.surface, 12f,
            if (draft.otherText(index).isNotBlank()) R.color.accent else R.color.border,
        )
        forward?.able(!isBusy && if (draft.isLast) draft.isReady else draft.answer(index).isNotEmpty())
    }
    for (choice in question.options) {
        val box = option(choice) {
            draft.toggle(index, choice.label)
            if (!question.multiSelect && other?.text?.isNotEmpty() == true) other?.setText("")
            refresh()
        }
        boxes.add(box to choice.label)
        card.addView(box)
    }
    val written = field(R.string.other_answer, draft.otherText(index)) { text ->
        if (text != draft.otherText(index)) {
            draft.write(index, text)
            refresh()
        }
    }
    other = written
    card.addView(written, params().apply { topMargin = context.dp(8) })
    val next = context.pill(context.getString(if (draft.isLast) R.string.send_answer else R.string.next), true) {
        if (!draft.isLast) {
            draft.index = index + 1
            redraw()
        } else if (draft.isReady) {
            val answers = JSONObject()
            draft.answers().forEach { (name, value) -> answers.put(name, value) }
            submit(Api.permissionBody(true, JSONObject(request.input.toString()).put("answers", answers)))
        }
    }
    forward = next
    val row = if (index == 0) {
        buttons(next)
    } else {
        buttons(
            context.pill(context.getString(R.string.previous), false) {
                draft.index = index - 1
                redraw()
            },
            next,
        )
    }
    card.addView(row)
    refresh()
    return card
}

/** A tool waiting for a yes or a no. */
fun CardHost.permissionCard(request: PermissionRequest, isOpen: Boolean, isBusy: Boolean, toggle: () -> Unit, submit: (JSONObject) -> Unit): View {
    val card = card(kicker(context.getString(R.string.permission)))
    card.addView(title(context.getString(R.string.permission_ask, providerName(request.provider), request.toolName)))
    val summary = inputSummary(request.input)
    if (summary.isNotEmpty()) card.addView(muted(summary))
    val details = context.label(context.getString(if (isOpen) R.string.hide_details else R.string.show_details), 14f, R.color.accent)
    details.pad(0, 10)
    details.setOnClickListener { toggle() }
    card.addView(details)
    if (isOpen) {
        val raw = context.label(request.input.toString(2).take(20_000), 12f, R.color.text_2)
        raw.typeface = android.graphics.Typeface.MONOSPACE
        raw.background = context.box(R.color.surface_2, 8f)
        raw.pad(10, 8)
        raw.setTextIsSelectable(true)
        card.addView(raw)
    }
    val no = context.pill(context.getString(R.string.deny), false) { submit(Api.permissionBody(false)) }
    val yes = context.pill(context.getString(R.string.allow), true) { submit(Api.permissionBody(true)) }
    no.able(!isBusy)
    yes.able(!isBusy)
    card.addView(buttons(no, yes))
    return card
}

/** ExitPlanMode: the plan, to approve or send back. */
fun CardHost.planCard(request: PermissionRequest, comment: String, isBusy: Boolean, onComment: (String) -> Unit, submit: (JSONObject) -> Unit): View {
    val card = card(kicker(context.getString(R.string.permission)), title(context.getString(R.string.plan_title)))
    val plan = context.label("", 14.5f)
    markdown.show(plan, request.input.text("plan"))
    plan.tappable({}, { copy(request.input.text("plan")) })
    card.addView(plan.margins(top = 8))
    val input = field(R.string.plan_comment, comment, onComment)
    card.addView(input, params().apply { topMargin = context.dp(10) })
    val no = context.pill(context.getString(R.string.reject), false) {
        submit(Api.permissionBody(false, message = input.text.toString().trim().ifEmpty { context.getString(R.string.plan_rejected) }))
    }
    val yes = context.pill(context.getString(R.string.approve), true) { submit(Api.permissionBody(true)) }
    no.able(!isBusy)
    yes.able(!isBusy)
    card.addView(buttons(no, yes))
    return card
}

/** A question already answered stays where it was asked, with what was chosen. */
fun CardHost.answeredCard(answered: Answered): View {
    val card = card(kicker(context.getString(R.string.answered), R.color.success))
    for (question in answered.questions) {
        card.addView(muted(questionDisplayText(question.question)).margins(top = 10))
        card.addView(context.label(questionDisplayText(answered.answers[question.question].orEmpty()).ifEmpty { context.getString(R.string.no_answer) }, 15f, R.color.text, true).margins(top = 3))
    }
    return card
}

/** The screen's own key hints are not something to read. */
private val HINT = Regex("""^(press |↑/↓|esc to|enter to)""", RegexOption.IGNORE_CASE)

/** A one-time code, as sign-in screens show it. */
private val CODE = Regex("""^[A-Z0-9]{3,6}(-[A-Z0-9]{3,6})+$""")

/** A question the CLI shows in its terminal: the answer is typed there for the person. */
fun CardHost.terminalCard(provider: String, attention: Attention, isBusy: Boolean, submit: (String, JSONObject) -> Unit): View {
    val question = attention.question
        ?: return card(kicker(context.getString(R.string.question)), title(context.getString(R.string.answer_on_computer, attention.reason)))
    val prompt = question.prompt
    fun send(body: JSONObject) = submit(question.id, body)
    if (question.kind == "trust" || prompt == null) {
        val card = card(
            kicker(context.getString(R.string.permission)),
            title(context.getString(R.string.trust_title)),
            muted(context.getString(R.string.trust_body, providerName(provider), question.folder)),
        )
        val no = context.pill(context.getString(R.string.trust_no), false) { send(JSONObject().put("choice", "no")) }
        val yes = context.pill(context.getString(R.string.trust_yes), true) { send(JSONObject().put("choice", "yes")) }
        no.able(!isBusy)
        yes.able(!isBusy)
        card.addView(buttons(no, yes))
        return card
    }
    val card = card(kicker(context.getString(R.string.screen_asks, providerName(provider))), title(prompt.title))
    for (line in prompt.lines.filter { !HINT.containsMatchIn(it) && it !in prompt.links }) {
        if (CODE.matches(line)) {
            val code = context.label(line, 20f, R.color.text, true)
            code.typeface = android.graphics.Typeface.MONOSPACE
            card.addView(code.margins(top = 8))
            card.addView(context.pill(context.getString(R.string.copy), false) { copy(line) }.margins(top = 6))
        } else {
            card.addView(muted(line))
        }
    }
    for (link in prompt.links) {
        card.addView(muted(link))
        card.addView(
            buttons(
                context.pill(context.getString(R.string.copy), false) { copy(link) },
                context.pill(context.getString(R.string.open_link), true) { openLink(link) },
            ),
        )
    }
    prompt.options.forEachIndexed { index, choice ->
        val box = option(choice) { if (!isBusy) send(JSONObject().put("choice", index)) }
        paint(box, index == prompt.selected)
        card.addView(box)
    }
    if (prompt.input) {
        val input = field(R.string.paste_here) {}
        // A key or a code: not shown, not learnt by the keyboard.
        input.inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_PASSWORD
        card.addView(input, params().apply { topMargin = context.dp(8) })
        val send = context.pill(context.getString(R.string.send_answer), true) {
            val text = input.text.toString().trim()
            if (text.isNotEmpty()) send(JSONObject().put("text", text))
        }
        send.able(!isBusy)
        card.addView(buttons(send))
    }
    if (!prompt.approval) {
        val back = context.pill(context.getString(R.string.previous), false) { send(JSONObject().put("cancel", true)) }
        val close = context.pill(context.getString(R.string.close_session), false) { send(JSONObject().put("choice", "no")) }
        back.able(!isBusy)
        close.able(!isBusy)
        card.addView(buttons(back, close))
    }
    return card
}
