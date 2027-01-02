package com.godcli.android

/*
 * What the chat shows of a session, without Android: ports of
 * web/src/conversationState.ts, mentionedFiles.ts, chatWindow.ts and the
 * parts of MessageList.tsx the phone needs.
 */

/** A message the person or the agent wrote: the steps of the work, commands and notes are left out. */
fun isShown(m: Message): Boolean =
    m.kind == "text" && (m.role == "user" || m.role == "assistant") && !m.isCompactSummary && !m.isCommand &&
        (m.content.isNotBlank() || m.images.isNotEmpty() || m.files.isNotEmpty())

/** How many shown messages "older messages" adds, with the steps of the work among them. */
const val OLDER_MESSAGES = 20
private const val OLDER_PAGE = 200

/**
 * The messages before the newest [offset] ones, back to the [OLDER_MESSAGES]th shown one (or the first of all).
 * The server pages by row, steps of the work included, so one page can hold no shown message: it reads on.
 */
fun readOlder(offset: Int, read: (limit: Int, offset: Int) -> Page): Page {
    var messages = emptyList<Message>()
    while (true) {
        val page = read(OLDER_PAGE, offset + messages.size)
        messages = page.messages + messages
        val shown = messages.indices.filter { isShown(messages[it]) }
        val from = if (shown.size >= OLDER_MESSAGES) shown[shown.size - OLDER_MESSAGES] else 0
        val hasMore = from > 0 || (page.hasMore && page.messages.isNotEmpty())
        if (shown.size >= OLDER_MESSAGES || !hasMore) return Page(messages.drop(from), page.total, hasMore)
    }
}

/**
 * Merges messages by id: one read again takes the place of its old copy, new
 * ones go after (or before, for older pages).
 */
fun mergeMessages(current: List<Message>, incoming: List<Message>, prepend: Boolean = false): List<Message> {
    val next = current.toMutableList()
    val index = HashMap<String, Int>()
    current.forEachIndexed { i, m -> index[m.id] = i }
    val fresh = mutableListOf<Message>()
    var changed = false
    for (m in incoming) {
        val at = index[m.id]
        if (at == null) {
            index[m.id] = -1
            fresh.add(m)
        } else if (at >= 0 && next[at] != m) {
            next[at] = m
            changed = true
        }
    }
    if (!changed && fresh.isEmpty()) return current
    return if (prepend) fresh + next else next + fresh
}

/** Merges the newest page: a message the live updates missed goes before the one it precedes in the page. */
fun mergeInPlace(current: List<Message>, page: List<Message>): List<Message> {
    val known = current.mapTo(HashSet()) { it.id }
    if (page.all { it.id in known }) return mergeMessages(current, page)
    var next = mergeMessages(current, page.filter { it.id in known })
    for (i in page.indices.reversed()) {
        val m = page[i]
        if (m.id in known) continue
        val after = page.subList(i + 1, page.size).firstOrNull { it.id in known }
        val at = if (after != null) next.indexOfFirst { it.id == after.id } else -1
        next = if (at < 0) next + m else next.subList(0, at) + m + next.subList(at, next.size)
        known.add(m.id)
    }
    return next
}

/** A handoff to another agent comes before what the person wrote: only that shows. */
fun withoutHandoff(text: String): String {
    if (!text.startsWith("Passaggio di consegne ")) return text
    val at = text.lastIndexOf("\n\n---\n\n")
    return if (at < 0) text else text.substring(at + 7)
}

/** Whether a message sent from here has come back from the computer. */
fun isEchoed(echo: String, sent: Message): Boolean {
    if (sent.role != "user" || sent.kind != "text") return false
    val text = echo.trim()
    val got = sent.content.trim()
    return got == text || (text.isNotEmpty() && got.endsWith("\n---\n\n$text"))
}

private val ABSOLUTE = Regex("""^([a-zA-Z]:[\\/]|\\\\|/)""")

fun fullPath(path: String, cwd: String): String {
    val p = path.trim()
    if (ABSOLUTE.containsMatchIn(p)) return p
    val base = cwd.trimEnd('\\', '/')
    if (base.isEmpty()) return ""
    return base + (if ('\\' in base) "\\" else "/") + p.replace(Regex("""^\.[\\/]"""), "")
}

/** The path inside the folder, with forward slashes; null when it lies outside. */
fun insideFolder(path: String, cwd: String): String? {
    fun norm(s: String) = s.replace('\\', '/').trimEnd('/')
    val a = norm(path)
    val b = norm(cwd)
    if (b.isEmpty() || !a.startsWith("$b/", ignoreCase = true)) return null
    val inside = a.substring(b.length + 1)
    return inside.takeUnless { part -> part.split('/').any { it == ".." } }
}

/** The block a Claude answer attaches files with (internal/server/question_images_routes.go). */
private val ATTACH = Regex("""(^|\n)```allegati[^\S\n]*\n([\s\S]*?)(\n```[^\S\n]*(?=\n|$)|$)""")

data class Attached(val text: String, val paths: List<String>)

/** An answer without its attachment blocks, and the files they name. A block still streaming is hidden too. */
fun attachedFiles(text: String, cwd: String): Attached {
    val paths = mutableListOf<String>()
    val rest = ATTACH.replace(text) { match ->
        for (line in match.groupValues[2].split('\n')) {
            val path = line.trim().replace(Regex("""^[-*]\s+"""), "").replace(Regex("""^[`"]|[`"]$"""), "")
            if (path.isNotEmpty()) fullPath(path, cwd).takeIf { it.isNotEmpty() }?.let(paths::add)
        }
        match.groupValues[1]
    }
    return Attached(rest.trimEnd(), paths.distinct())
}

private val MENTIONED = Regex("""\.(png|jpe?g|gif|webp|bmp|svg|avif|ico|tiff?|mp4|m4v|webm|mov|ogv|mkv|avi|mp3|wav|ogg|oga|m4a|flac|pdf)$""", RegexOption.IGNORE_CASE)
private val SCHEME = Regex("""^[a-z][\w+.-]*://""", RegexOption.IGNORE_CASE)

/**
 * The full paths the media an answer names may be at (agents other than Claude
 * attach nothing): only candidates, the ones that exist get a card.
 */
fun mentionedMedia(text: String, cwd: String): List<String> {
    if (text.isEmpty()) return emptyList()
    val bare = text.replace(Regex("""```[\s\S]*?```"""), "")
    val pieces = Regex("""`([^`\n]{1,400})`""").findAll(bare).map { it.groupValues[1].trim() }.toList() +
        Regex("""\]\(([^)\s]{1,400})\)""").findAll(bare).map { decodePercent(it.groupValues[1]).trim() }.toList()
    val folders = pieces.filter { !MENTIONED.containsMatchIn(it) && ('/' in it || '\\' in it) && !SCHEME.containsMatchIn(it) }
        .map { fullPath(it, cwd) }.filter { it.isNotEmpty() }
    val out = mutableListOf<String>()
    fun add(p: String) {
        if (p.isNotEmpty() && out.none { it.equals(p, ignoreCase = true) }) out.add(p)
    }
    for (p in pieces) {
        if (!MENTIONED.containsMatchIn(p) || SCHEME.containsMatchIn(p)) continue
        if (ABSOLUTE.containsMatchIn(p)) {
            add(p)
            continue
        }
        folders.forEach { add(fullPath(p, it)) }
        add(fullPath(p, cwd))
    }
    return out.take(40)
}

/** "%20" back to a space; a "+" stays. */
fun decodePercent(value: String): String = try {
    java.net.URLDecoder.decode(value.replace("+", "%2B"), "UTF-8")
} catch (_: IllegalArgumentException) {
    value
}

enum class FileKind { IMAGE, VIDEO, OTHER }

private val IMAGE_NAME = Regex("""\.(png|jpe?g|gif|webp|bmp|avif|ico)$""", RegexOption.IGNORE_CASE)
private val VIDEO_NAME = Regex("""\.(mp4|m4v|webm|mov|ogv|mkv)$""", RegexOption.IGNORE_CASE)

/** What GET /api/fs/media serves (internal/server/open_routes.go). */
private val SERVED = Regex("""\.(png|jpe?g|gif|webp|bmp|avif|ico|mp4|m4v|webm|mov|ogv|mp3|wav|ogg|oga|m4a|flac|pdf)$""", RegexOption.IGNORE_CASE)

fun kindOf(name: String): FileKind = when {
    IMAGE_NAME.containsMatchIn(name) -> FileKind.IMAGE
    VIDEO_NAME.containsMatchIn(name) -> FileKind.VIDEO
    else -> FileKind.OTHER
}

/** An upload as POST /api/assets names it: images, then other files with their own name. */
private val STORED_IMAGE = Regex("""^[0-9]{13}-[0-9a-f]{16}\.(?:png|jpg|webp|gif)$""")
private val STORED_FILE = Regex("""^[0-9]{13}-[0-9a-f]{16}-([A-Za-z0-9._-]{1,100})$""")

/** The name to show of a file: an upload loses its prefix. */
fun displayName(path: String, name: String = ""): String =
    name.ifEmpty { baseName(path).let { base -> STORED_FILE.find(base)?.groupValues?.get(1) ?: base } }

/**
 * Where the phone can read a file of the computer: an upload from the assets,
 * else from the session's folder, else (media only) by its full path. Null
 * when it cannot.
 */
fun fileAddress(path: String, cwd: String, mtime: Long = 0): String? {
    val base = baseName(path)
    if (STORED_IMAGE.matches(base) || STORED_FILE.matches(base)) return "/api/assets/${encode(base)}"
    val inside = insideFolder(path, cwd)
    if (inside != null) return "/api/workspace/raw?root=${encode(cwd)}&path=${encode(inside)}&v=$mtime"
    return if (SERVED.containsMatchIn(base)) "/api/fs/media?path=${encode(path)}&v=$mtime" else null
}

/** The address of a picture of a message; "" when it has none (its data is inline). */
fun imageAddress(image: ImageRef): String = when {
    image.url.isNotEmpty() -> image.url
    image.data.isNotEmpty() || image.path.isEmpty() -> ""
    STORED_IMAGE.matches(baseName(image.path)) -> "/api/assets/${encode(baseName(image.path))}"
    else -> "/api/fs/media?path=${encode(image.path)}"
}

/** One thing of the chat's list. */
sealed interface ChatItem {
    val key: String

    /** A message; [cards] are the files an answer attaches. */
    data class Text(val message: Message, val text: String, val cards: List<String>, val isPending: Boolean = false) : ChatItem {
        override val key get() = message.id
    }

    data class AnsweredCard(val answered: Answered) : ChatItem {
        override val key get() = "q:${answered.id}"
    }
}

fun textItem(m: Message, cwd: String, isPending: Boolean = false): ChatItem.Text {
    if (m.role == "user") return ChatItem.Text(m, withoutHandoff(m.content), emptyList(), isPending)
    if (m.provider == "claude") {
        val attached = attachedFiles(m.content, cwd)
        return ChatItem.Text(m, attached.text, attached.paths, isPending)
    }
    return ChatItem.Text(m, m.content, mentionedMedia(m.content, cwd), isPending)
}

/**
 * The messages, with the answered questions put where they were asked (before
 * the first message written after), then the messages still on their way.
 */
fun chatItems(messages: List<Message>, answered: List<Answered>, pending: List<Message>, cwd: String): List<ChatItem> {
    val out = mutableListOf<ChatItem>()
    val queue = ArrayDeque(answered.sortedBy { millis(it.askedAt) })
    for (m in messages) {
        val at = millis(m.timestamp)
        while (queue.isNotEmpty() && at > 0 && millis(queue.first().askedAt) < at) out.add(ChatItem.AnsweredCard(queue.removeFirst()))
        if (isShown(m)) out.add(textItem(m, cwd))
    }
    queue.forEach { out.add(ChatItem.AnsweredCard(it)) }
    pending.forEach { out.add(textItem(it, cwd, isPending = true)) }
    return out
}

/** The answers of a question card being filled in, one question at a time. */
class QuestionDraft(val questions: List<Question>) {
    var index = 0
    private val chosen = HashMap<Int, MutableSet<String>>()
    private val other = HashMap<Int, String>()

    fun isChosen(question: Int, label: String) = chosen[question]?.contains(label) == true

    fun otherText(question: Int) = other[question].orEmpty()

    fun toggle(question: Int, label: String) {
        val set = chosen.getOrPut(question) { linkedSetOf() }
        if (label in set) {
            set.remove(label)
        } else {
            if (!questions[question].multiSelect) {
                set.clear()
                other.remove(question)
            }
            set.add(label)
        }
    }

    /** "Altra risposta": writing one drops the choice of a single-answer question. */
    fun write(question: Int, text: String) {
        if (text.isEmpty()) {
            other.remove(question)
        } else {
            other[question] = text
            if (!questions[question].multiSelect) chosen.remove(question)
        }
    }

    fun answer(question: Int): String {
        val picked = questions[question].options.map { it.label }.filter { isChosen(question, it) }
        val written = other[question]?.trim().orEmpty()
        return (picked + listOfNotNull(written.ifEmpty { null })).joinToString(", ")
    }

    val isLast get() = index >= questions.size - 1

    val isReady get() = questions.isNotEmpty() && questions.indices.all { answer(it).isNotEmpty() }

    /** By the question's text, as AskUserQuestion expects them. */
    fun answers(): Map<String, String> = questions.indices.associate { questions[it].question to answer(it) }
}

/** The line that says what a tool call does: its command, file, pattern or address. */
fun inputSummary(input: org.json.JSONObject): String {
    for (key in listOf("command", "file_path", "path", "pattern", "url", "query", "description", "prompt")) {
        val value = input.opt(key) as? String ?: continue
        if (value.isNotBlank()) return if (value.length > 300) value.take(300) + "…" else value
    }
    return ""
}
