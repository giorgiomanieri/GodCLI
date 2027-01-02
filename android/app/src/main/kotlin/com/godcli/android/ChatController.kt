package com.godcli.android

import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.widget.LinearLayout
import android.widget.ProgressBar
import android.widget.ScrollView
import android.widget.TextView
import java.io.IOException
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import java.util.concurrent.Executor
import java.util.concurrent.Executors
import org.json.JSONObject

/** The session on screen; an empty id is a new one, created by its first message. */
data class OpenSession(val ref: Ref, val cwd: String, val title: String)

private const val PAGE = 60
private const val FILL_PAGE = 200
private const val FILL_PAGES = 10
private const val KEEP_LAST = 10
private const val MAX_CARDS = 10

/**
 * One session's conversation (web/src/conversationState.ts): loaded from the
 * computer, kept live by its events, drawn into [column]. Used from the main thread.
 */
class ChatController(
    private val host: Host,
    private val scroll: ScrollView,
    column: LinearLayout,
    private val state: LiveState,
) {
    interface Host : CardHost {
        val api: Api
        val worker: Executor

        /** Title, light and the composer's buttons. */
        fun chatChanged()

        /** A new session got its id, or a session went on under another one. */
        fun sessionMoved(session: OpenSession)

        fun apiFailed(error: IOException)

        /** What was written comes back when a message could not be sent. */
        fun sendFailed(text: String)
    }

    private val main = Handler(Looper.getMainLooper())
    private val context get() = host.context
    private val rows = KeyedColumn(column)

    var session: OpenSession? = null
        private set
    private var generation = 0
    private var messages = emptyList<Message>()
    private var pending = emptyList<Message>()
    private var permissions = emptyList<PermissionRequest>()
    private var answered = emptyList<Answered>()
    private var hasMore = false
    private var isLoading = false
    private var error = ""
    var activity = "idle"
        private set
    private var isSending = false
    private var localCount = 0

    private val sender = Executors.newSingleThreadExecutor()
    /** Whether the newest message is in view, to keep it there as things load. */
    private var stick = true
    /** Told whether the end of the chat is out of sight: the button to reach it shows then. */
    var onAway: (Boolean) -> Unit = {}

    private val timesShown = HashSet<String>()
    private val drafts = HashMap<String, QuestionDraft>()
    private val comments = HashMap<String, String>()
    private val busy = HashSet<String>()
    private val details = HashSet<String>()
    private val files = HashMap<String, List<FileEntry>>()
    private val asked = HashSet<String>()

    init {
        scroll.setOnScrollChangeListener { _, _, _, _, _ ->
            stick = atBottom()
            onAway(!stick)
        }
        val follow = View.OnLayoutChangeListener { _, _, _, _, _, _, _, _, _ ->
            if (stick) scrollToBottom()
            // The chat can grow, or be changed, without a scroll: look again once it is laid out.
            scroll.post { onAway(!atBottom()) }
        }
        scroll.addOnLayoutChangeListener(follow)
        column.addOnLayoutChangeListener(follow)
    }

    val isWorking get() = activity == "working"

    val light: Light
        get() {
            val open = session ?: return Light.OFF
            val light = lightOf(open.ref, state.live, state.attention.keys)
            return when {
                permissions.isNotEmpty() -> Light.WAITING
                isWorking && light != Light.WAITING -> Light.WORKING
                else -> light
            }
        }

    fun open(next: OpenSession?) {
        generation++
        session = next
        messages = emptyList()
        pending = emptyList()
        permissions = emptyList()
        answered = emptyList()
        hasMore = false
        isLoading = false
        isSending = false
        error = ""
        activity = next?.let { state.live[it.ref.key] } ?: "idle"
        timesShown.clear()
        drafts.clear()
        comments.clear()
        busy.clear()
        details.clear()
        files.clear()
        asked.clear()
        main.removeCallbacksAndMessages(null)
        rows.clear()
        render(toBottom = true)
        refresh()
        keepUp()
    }

    fun close() {
        main.removeCallbacksAndMessages(null)
        sender.shutdown()
    }

    /** The title and folder of a session opened by its id alone, as from a notification. */
    fun describe(found: Session) {
        val open = session?.takeIf { it.ref == found.ref } ?: return
        val next = open.copy(cwd = found.cwd.ifEmpty { open.cwd }, title = found.label)
        if (next == open) return
        session = next
        // The files of the folder can now be read.
        if (next.cwd != open.cwd) rows.clear()
        render()
    }

    /** While the agent works, the newest page every few seconds: a live update can get lost. */
    private fun keepUp() {
        main.postDelayed(
            object : Runnable {
                override fun run() {
                    if (activity != "idle") catchUp()
                    main.postDelayed(this, 5_000)
                }
            },
            5_000,
        )
    }

    /** Runs [read] in the background and gives it back, unless another session is on screen by then. */
    private fun <T> load(read: () -> T, failed: (IOException) -> Unit = {}, done: (T) -> Unit) {
        val started = generation
        host.worker.execute {
            try {
                val result = read()
                main.post { if (started == generation) done(result) }
            } catch (e: IOException) {
                main.post {
                    if (started == generation) failed(e)
                    host.apiFailed(e)
                }
            }
        }
    }

    /** The newest page and the open requests, merged with what is already shown. */
    fun refresh() {
        val ref = session?.ref?.takeIf { it.id.isNotEmpty() } ?: return
        val api = host.api
        isLoading = true
        render()
        load(
            {
                // A session just started may have no transcript yet.
                val page = try {
                    api.messages(ref, PAGE, 0)
                } catch (e: ApiException) {
                    if (e.status != 404 || e.message.isNullOrEmpty()) throw e
                    null
                }
                page to api.permissions(ref)
            },
            {
                isLoading = false
                error = context.getString(R.string.load_failed)
                render()
            },
        ) { (page, open) ->
            isLoading = false
            error = ""
            val isFirst = messages.isEmpty()
            if (page != null) {
                receive(page.messages)
                if (isFirst) hasMore = page.hasMore
            }
            permissions = open
            render(toBottom = isFirst)
            host.chatChanged()
            if (page != null && isFirst) fill(0)
        }
        load({ api.answered(ref) }) {
            answered = it
            render()
        }
    }

    /** Reads older pages until the chat has its last messages, or none are left. */
    private fun fill(done: Int) {
        if (done >= FILL_PAGES || !hasMore || messages.count(::isShown) >= KEEP_LAST) return
        older(FILL_PAGE) { fill(done + 1) }
    }

    /** The next older messages: those [readOlder] finds, or one page of [limit] rows. */
    private fun older(limit: Int = 0, then: () -> Unit = {}) {
        val ref = session?.ref ?: return
        if (isLoading) return
        isLoading = true
        render()
        val api = host.api
        val offset = messages.size
        load(
            { if (limit > 0) api.messages(ref, limit, offset) else readOlder(offset) { size, from -> api.messages(ref, size, from) } },
            { isLoading = false; render() },
        ) { page ->
            isLoading = false
            messages = mergeMessages(messages, page.messages, prepend = true)
            hasMore = page.hasMore
            render(keepPlace = true)
            then()
        }
    }

    private fun receive(incoming: List<Message>) {
        messages = mergeInPlace(messages, incoming)
        if (pending.isNotEmpty()) pending = pending.filter { echo -> incoming.none { isEchoed(echo.content, it) && it.id !in asked } }
    }

    private fun catchUp() {
        val ref = session?.ref?.takeIf { it.id.isNotEmpty() } ?: return
        val api = host.api
        load({ api.messages(ref, PAGE, 0) }) { page ->
            receive(page.messages)
            render()
        }
    }

    private val catchUpSoon = Runnable { catchUp() }
    private val refreshSoon = Runnable { refresh() }

    private fun isMine(ref: Ref) = session?.ref == ref && ref.id.isNotEmpty()

    /** After [state] has taken the event. */
    fun onEvent(event: ServerEvent) {
        val open = session ?: return
        when (event) {
            is ServerEvent.Messages -> if (isMine(event.ref)) {
                receive(event.messages)
                render()
                main.removeCallbacks(catchUpSoon)
                main.postDelayed(catchUpSoon, 1_500)
            }
            is ServerEvent.Permission -> if (isMine(Ref(event.request.provider, event.request.sessionId))) {
                permissions = permissions.filter { it.id != event.request.id } + event.request
                render()
            }
            is ServerEvent.PermissionResolved -> if (permissions.any { it.id == event.id }) {
                permissions = permissions.filter { it.id != event.id }
                render()
                // Answered elsewhere, perhaps with a question's answers.
                main.removeCallbacks(refreshSoon)
                main.postDelayed(refreshSoon, 600)
            }
            is ServerEvent.Activity -> if (isMine(event.ref)) {
                activity = event.state
                isSending = false
                if (event.error.isNotEmpty()) error = context.getString(R.string.turn_error, providerName(event.ref.provider), event.error)
                // A turn ended: the newest page brings what the live updates may have missed.
                if (event.state == "idle") {
                    main.removeCallbacks(refreshSoon)
                    main.postDelayed(refreshSoon, 600)
                }
                render()
            }
            is ServerEvent.SessionStarted -> if (event.previousSessionId.isNotEmpty() && isMine(Ref(event.ref.provider, event.previousSessionId)) && event.ref.id != open.ref.id) {
                val moved = open.copy(ref = event.ref)
                open(moved)
                host.sessionMoved(moved)
            } else {
                render()
            }
            is ServerEvent.Attention -> render()
            ServerEvent.CatalogChanged -> Unit
        }
        host.chatChanged()
    }

    /** The live states were read again. */
    fun liveChanged() {
        val open = session ?: return
        // A message on its way has not started the session yet.
        if (!isSending) activity = state.live[open.ref.key] ?: "idle"
        render()
        host.chatChanged()
    }

    fun send(text: String, attachments: List<Asset>) {
        val open = session ?: return
        val api = host.api
        val echo = Message(
            id = "local:${++localCount}",
            timestamp = Instant.now().toString(),
            provider = open.ref.provider,
            kind = "text",
            role = "user",
            content = text,
            images = attachments.filter { it.mediaType.startsWith("image/") }.map { ImageRef("", it.mediaType, "", it.url) },
            files = attachments.filter { !it.mediaType.startsWith("image/") }.map { FileRef(it.path, "") },
        )
        // What is already shown with the same words is not the answer to this send.
        messages.filter { isEchoed(text, it) }.forEach { asked.add(it.id) }
        pending = pending + echo
        error = ""
        isSending = true
        val wasIdle = activity == "idle"
        activity = "working"
        render(toBottom = true)
        host.chatChanged()
        val started = generation
        sender.execute {
            try {
                val result = api.send(open.ref, open.cwd, text, attachments.map { it.path })
                main.post {
                    if (started != generation) return@post
                    isSending = false
                    if (open.ref.id.isEmpty() && result.sessionId.isNotEmpty()) {
                        val moved = open.copy(ref = Ref(result.provider, result.sessionId))
                        session = moved
                        // Its events may have come before its id was known here.
                        activity = state.live[moved.ref.key] ?: activity
                        host.sessionMoved(moved)
                        refresh()
                    }
                    main.postDelayed(catchUpSoon, 1_500)
                }
            } catch (e: IOException) {
                main.post {
                    if (started != generation) return@post
                    pending = pending.filter { it.id != echo.id }
                    isSending = false
                    if (wasIdle) activity = "idle"
                    // A connection that failed answers in Java's words: the app says it in its own.
                    val why = if (e is ApiException) e.message.orEmpty() else context.getString(R.string.not_reachable)
                    error = context.getString(R.string.send_failed, why)
                    host.sendFailed(text)
                    render()
                    host.chatChanged()
                    host.apiFailed(e)
                }
            }
        }
    }

    fun stop() {
        val ref = session?.ref ?: return
        val api = host.api
        load({ api.interrupt(ref) }, {
            error = it.message.orEmpty()
            render()
        }) { }
    }

    private fun answer(request: PermissionRequest, body: JSONObject) {
        val api = host.api
        if (!busy.add(request.id)) return
        render()
        load(
            { api.answerPermission(request.id, body) },
            {
                busy.remove(request.id)
                error = context.getString(R.string.not_sent)
                render()
                refresh()
            },
        ) {
            busy.remove(request.id)
            permissions = permissions.filter { it.id != request.id }
            // An answered question stays in the chat (the server keeps it too).
            val answers = body.optJSONObject("updatedInput")?.optJSONObject("answers")
            if (request.toolName == "AskUserQuestion" && answers != null && answered.none { it.id == request.id }) {
                answered = answered + Answered(
                    request.id, Json.questions(request.input.optJSONArray("questions")),
                    answers.keys().asSequence().associateWith { answers.text(it) }, request.createdAt,
                )
            }
            render(toBottom = true)
            host.chatChanged()
        }
    }

    private fun answerTerminal(id: String, body: JSONObject) {
        val ref = session?.ref ?: return
        val api = host.api
        if (!busy.add(id)) return
        render()
        load(
            { api.answerQuestion(id, body) },
            {
                busy.remove(id)
                error = context.getString(R.string.not_sent)
                render()
            },
        ) {
            busy.remove(id)
            state.attention.remove(ref.key)
            render()
            host.chatChanged()
        }
    }

    /** Which of the files an answer attaches exist, asked once. */
    private fun entriesOf(item: ChatItem.Text): List<FileEntry>? {
        if (item.cards.isEmpty()) return emptyList()
        val key = "${item.message.id}|${item.cards.joinToString("|")}"
        files[key]?.let { return it }
        if (asked.add(key)) {
            val api = host.api
            val cards = item.cards.take(40)
            load({ api.stat(cards) }, { asked.remove(key) }) { found ->
                files[key] = found.distinctBy { it.path.lowercase().replace('\\', '/') }.take(MAX_CARDS)
                render()
            }
        }
        return null
    }

    private fun atBottom(): Boolean {
        val content = scroll.getChildAt(0) ?: return true
        return content.height - scroll.height - scroll.scrollY < context.dp(80)
    }

    fun scrollToBottom() = scroll.post { scroll.scrollTo(0, scroll.getChildAt(0)?.height ?: 0) }

    fun render(toBottom: Boolean = false, keepPlace: Boolean = false) {
        val open = session
        if (open == null) {
            rows.render(listOf(Row("empty", "empty") { notice(context.getString(R.string.pick_session), R.color.text_muted) }))
            return
        }
        val follow = toBottom || (stick && atBottom())
        if (toBottom) stick = true
        val heightBefore = scroll.getChildAt(0)?.height ?: 0
        val scrollBefore = scroll.scrollY
        val list = mutableListOf<Row>()
        if (isLoading && messages.isEmpty()) {
            list.add(Row("loading", "loading") { spinner(context.getString(R.string.loading)) })
        } else if (hasMore) {
            list.add(
                Row("older", "older") {
                    notice(context.getString(R.string.load_older), R.color.accent).apply { setOnClickListener { older() } }
                },
            )
        }
        for (item in chatItems(messages, answered, pending, open.cwd)) {
            when (item) {
                is ChatItem.AnsweredCard -> list.add(Row(item.key, item.answered) { spaced(host.answeredCard(item.answered)) })
                is ChatItem.Text -> {
                    val entries = entriesOf(item)
                    list.add(Row(item.key, listOf(item, entries.orEmpty())) { messageView(item, entries.orEmpty(), open) })
                }
            }
        }
        permissions.firstOrNull()?.let { request -> list.add(permissionRow(request)) }
        if (permissions.size > 1) {
            list.add(Row("queued", permissions.size) { notice(context.getString(R.string.more_queued, permissions.size - 1), R.color.text_muted) })
        }
        if (permissions.isEmpty()) {
            state.attention[open.ref.key]?.let { attention ->
                val id = attention.question?.id.orEmpty()
                list.add(
                    Row("terminal", listOf(attention, id in busy)) {
                        spaced(host.terminalCard(open.ref.provider, attention, id in busy, ::answerTerminal))
                    },
                )
            }
        }
        if (isWorking && permissions.isEmpty()) list.add(Row("working", "working") { spinner(context.getString(R.string.working)) })
        if (error.isNotEmpty()) {
            list.add(
                Row("error", error) {
                    notice(error, R.color.danger).apply {
                        setOnClickListener {
                            error = ""
                            render()
                        }
                    }
                },
            )
        }
        rows.render(list)
        if (keepPlace) {
            stick = false
            scroll.post {
                val grown = (scroll.getChildAt(0)?.height ?: 0) - heightBefore
                scroll.scrollTo(0, scrollBefore + grown)
            }
        } else if (follow) {
            scrollToBottom()
        }
    }

    private fun permissionRow(request: PermissionRequest): Row {
        val isBusy = request.id in busy
        val questions = if (request.toolName == "AskUserQuestion") Json.questions(request.input.optJSONArray("questions")) else emptyList()
        if (questions.isNotEmpty()) {
            val draft = drafts.getOrPut(request.id) { QuestionDraft(questions) }
            return Row("p:${request.id}", listOf(draft.index, isBusy)) {
                spaced(host.questionCard(request, draft, isBusy, { render(toBottom = true) }) { answer(request, it) })
            }
        }
        if (request.toolName == "ExitPlanMode") {
            return Row("p:${request.id}", isBusy) {
                spaced(host.planCard(request, comments[request.id].orEmpty(), isBusy, { comments[request.id] = it }) { answer(request, it) })
            }
        }
        val isOpen = request.id in details
        return Row("p:${request.id}", listOf(isOpen, isBusy)) {
            spaced(
                host.permissionCard(request, isOpen, isBusy, {
                    if (!details.remove(request.id)) details.add(request.id)
                    render()
                }) { answer(request, it) },
            )
        }
    }

    private fun spaced(view: View): View = view.apply {
        layoutParams = params().apply { topMargin = context.dp(12) }
    }

    private fun notice(text: String, color: Int): TextView = context.label(text, 14f, color).apply {
        gravity = Gravity.CENTER
        pad(12, 14)
        layoutParams = params()
    }

    private fun spinner(text: String): View = context.row(
        ProgressBar(context).apply { layoutParams = params(context.dp(14), context.dp(14)) },
        context.label(text, 14f, R.color.text_muted).margins(left = 9),
    ).apply {
        layoutParams = params().apply { topMargin = context.dp(12) }
    }

    /** The person's message on the right in a bubble, the answer across the whole width. */
    private fun messageView(item: ChatItem.Text, entries: List<FileEntry>, open: OpenSession): View {
        val message = item.message
        val isUser = message.role == "user"
        val box = context.column()
        box.layoutParams = params().apply { topMargin = context.dp(12) }
        if (isUser) {
            box.gravity = Gravity.END
        } else {
            // Each answer in its own frame: two in a row must not read as one.
            box.background = context.box(R.color.surface, 16f, R.color.message_border).apply { setStroke(context.dp(2), context.getColor(R.color.message_border)) }
            box.pad(12, 10)
        }
        val time = context.label(messageTime(message.timestamp, Instant.now(), ZoneId.systemDefault(), Locale.getDefault()), 12f, R.color.text_muted)
        time.visibility = if (message.id in timesShown) View.VISIBLE else View.GONE
        time.layoutParams = params(WRAP).apply {
            topMargin = context.dp(3)
            if (isUser) gravity = Gravity.END
        }
        val toggle = {
            if (!timesShown.remove(message.id)) timesShown.add(message.id)
            time.visibility = if (message.id in timesShown) View.VISIBLE else View.GONE
        }

        val pictures = message.images.mapIndexed { index, image ->
            Media(imageAddress(image), image.path.let { if (it.isEmpty()) "image-${index + 1}" else baseName(it) }, false, image.data)
        }.filter { it.address.isNotEmpty() || it.data.isNotEmpty() }
        val attachedMedia = entries.filter { kindOf(it.path) != FileKind.OTHER }.mapNotNull { entry ->
            fileAddress(entry.path, open.cwd, entry.mtime)?.let { Media(it, baseName(entry.path), kindOf(entry.path) == FileKind.VIDEO) }
        }
        val others = entries.filter { kindOf(it.path) == FileKind.OTHER || fileAddress(it.path, open.cwd) == null }

        fun addMedia(list: List<Media>) {
            if (list.isEmpty()) return
            val videos = list.filter { it.isVideo }
            val images = list.filter { !it.isVideo }
            val ordered = images + videos
            if (images.isNotEmpty()) {
                val grid = host.mediaGrid(images, if (isUser) 130 else 260)
                val width = if (isUser) context.dp(if (images.size == 1) 200 else 260) else MATCH
                box.addView(grid, params(width).apply { topMargin = context.dp(6) })
            }
            videos.forEachIndexed { i, video ->
                box.addView(host.mediaTile(video) { host.openMedia(ordered, images.size + i) }, params(MATCH, context.dp(230)).apply { topMargin = context.dp(10) })
            }
        }

        fun addChip(name: String, size: Long, path: String, address: String?) {
            val chip = context.row(
                android.widget.ImageView(context).apply {
                    setImageResource(R.drawable.ic_file)
                    imageTintList = android.content.res.ColorStateList.valueOf(context.getColor(R.color.text_2))
                },
                context.column(context.label(name, 14f), context.label(if (size > 0) formatSize(size) else "", 12f, R.color.text_muted).apply { if (size <= 0) visibility = View.GONE })
                    .margins(left = 10),
            )
            chip.background = context.pressable(context.box(R.color.surface_2, 12f), 12f)
            chip.pad(12, 10)
            chip.isClickable = true
            chip.setOnClickListener { if (address != null) host.openLink(path) else host.copy(path) }
            box.addView(chip, params(WRAP).apply { topMargin = context.dp(6) })
        }

        if (isUser) {
            addMedia(pictures)
            message.files.forEach { addChip(displayName(it.path, it.name), 0, it.path, fileAddress(it.path, open.cwd)) }
        }
        if (item.text.isNotBlank()) {
            val text = context.label("", 15.5f, if (message.isError) R.color.danger else R.color.text)
            text.setLineSpacing(0f, 1.2f)
            if (isUser) {
                // What the person wrote is shown as written; only its addresses become links.
                text.text = item.text.trim('\n')
                android.text.util.Linkify.addLinks(text, android.text.util.Linkify.WEB_URLS or android.text.util.Linkify.EMAIL_ADDRESSES)
                text.movementMethod = null
                text.setLinkTextColor(context.getColor(R.color.accent))
                text.background = context.box(R.color.accent_soft, 18f).apply {
                    val big = context.dp(18f).toFloat()
                    val small = context.dp(4f).toFloat()
                    cornerRadii = floatArrayOf(big, big, big, big, small, small, big, big)
                }
                text.pad(13, 8)
                text.maxWidth = (context.resources.displayMetrics.widthPixels * 0.82f).toInt()
            } else {
                host.markdown.show(text, item.text)
            }
            if (item.isPending) text.alpha = 0.7f
            text.tappable(toggle) { host.copy(item.text) }
            box.addView(text, params(if (isUser) WRAP else MATCH).apply { if (isUser && box.childCount > 0) topMargin = context.dp(6) })
        } else {
            box.setOnClickListener { toggle() }
        }
        if (!isUser) {
            addMedia(pictures)
            addMedia(attachedMedia)
            others.forEach { addChip(baseName(it.path), it.size, it.path, fileAddress(it.path, open.cwd, it.mtime)) }
        }
        box.addView(time)
        return box
    }
}

fun formatSize(size: Long): String = when {
    size < 1024 -> "$size B"
    size < 1024 * 1024 -> "${Math.round(size / 1024.0)} KB"
    else -> String.format(Locale.getDefault(), "%.1f MB", size / (1024.0 * 1024))
}
