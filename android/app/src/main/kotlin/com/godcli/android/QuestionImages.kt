package com.godcli.android

/*
 * The pictures and videos a question card shows: only those the question names
 * (a port of web/src/questionImages.ts).
 */

private const val MAX_IMAGES = 6
private const val EXTENSION = """\.(?:png|jpe?g|gif|webp|mp4|webm|mov)"""

/** One value that is a whole path (spaces allowed: backtick and link contents). */
private val WHOLE = Regex("""^(?:[A-Za-z]:[\\/]|[\\/]|\.{1,2}[\\/])?[^\r\n\t<>"|*?]*""" + EXTENSION + "$", RegexOption.IGNORE_CASE)

/** A path inside running text: no spaces, not the tail of a longer word or path, ending at the extension. */
private val INLINE = Regex("""(?<![\w\\/.:~%-])(?:[A-Za-z]:[\\/]|\.{1,2}[\\/])?[^\s"'`<>|*?()\[\]{}]*?""" + EXTENSION + """(?![\w-]|\.\w)""", RegexOption.IGNORE_CASE)
private val BACKTICK_SPAN = Regex("""`([^`\r\n]+)`""")
private val MARKDOWN_LINK = Regex("""(!?)\[[^\]\r\n]*]\(\s*(?:<([^>\r\n]+)>|([^)\s]+))(?:\s+"[^"]*")?\s*\)""")
private val URL_SCHEME = Regex("""^[a-z][a-z0-9+.-]*://""", RegexOption.IGNORE_CASE)

private fun stripFileScheme(value: String) =
    value.replace(Regex("""file:///(?=[A-Za-z]:)""", RegexOption.IGNORE_CASE), "").replace(Regex("""file://""", RegexOption.IGNORE_CASE), "")

/** One spelling per file: forward slashes, no leading "./", case-insensitive. */
private fun comparisonKey(value: String) = value.trim().replace(Regex("""\\+"""), "/").replace(Regex("""^(?:\./)+"""), "").lowercase()

private fun isLocalPath(value: String) = !URL_SCHEME.containsMatchIn(value) && !value.startsWith("data:") && WHOLE.matches(value)

/** The image paths a piece of text names, in order of appearance, each once. */
fun extractImagePaths(text: String): List<String> {
    val found = mutableListOf<Pair<Int, String>>()
    var remaining = stripFileScheme(text)
    // Spans that may hold spaces are read whole first, then blanked out.
    fun takeWhole(pattern: Regex, pick: (MatchResult) -> String?) {
        remaining = pattern.replace(remaining) { match ->
            val candidate = pick(match)?.trim()
            if (!candidate.isNullOrEmpty() && isLocalPath(candidate)) {
                found.add(match.range.first to candidate)
                " ".repeat(match.value.length)
            } else {
                match.value
            }
        }
    }
    takeWhole(MARKDOWN_LINK) { it.groups[2]?.value ?: it.groups[3]?.value }
    takeWhole(BACKTICK_SPAN) { it.groups[1]?.value }
    for (match in INLINE.findAll(remaining)) {
        if (!URL_SCHEME.containsMatchIn(match.value)) found.add(match.range.first to match.value)
    }
    return found.sortedBy { it.first }.map { it.second }.distinctBy(::comparisonKey)
}

private fun namedImages(question: Question): List<String> {
    val texts = listOf(question.question) + question.options.flatMap { listOf(it.label, it.description) }
    return texts.flatMap(::extractImagePaths).distinctBy(::comparisonKey).take(MAX_IMAGES)
}

/** The files of the question at [index]; none when they repeat the question above. */
fun questionImagesAt(questions: List<Question>, index: Int): List<String> {
    val own = namedImages(questions[index])
    fun key(paths: List<String>) = paths.joinToString("\n", transform = ::comparisonKey)
    return if (index > 0 && key(own) == key(namedImages(questions[index - 1]))) emptyList() else own
}

/** A question's text with each image path cut to its file name: the image itself is shown below it. */
fun questionDisplayText(text: String): String = extractImagePaths(text).fold(text) { shown, path ->
    val name = baseName(path)
    shown.replace("`$path`", name).replace(path, name)
}
