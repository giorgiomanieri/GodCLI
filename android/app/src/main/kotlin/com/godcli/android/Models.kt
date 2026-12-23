package com.godcli.android

import org.json.JSONArray
import org.json.JSONObject

/*
 * What GodCLI's API answers, as the app reads it. The field names are those of the
 * server (internal/transcript, internal/catalog, internal/server) and of the web
 * client (web/src/types.ts, events.ts); unknown fields are ignored.
 */

/** One session, wherever it is named. */
data class Ref(val provider: String, val id: String) {
    val key get() = "$provider:$id"
}

data class Project(
    val path: String,
    val name: String,
    val customName: String,
    val lastActivity: String,
    val pinned: Boolean,
    val archived: Boolean,
    val trashed: Boolean,
) {
    val label get() = customName.trim().ifEmpty { name.ifEmpty { baseName(path) } }
}

data class Session(
    val provider: String,
    val id: String,
    val title: String,
    val customTitle: String,
    val cwd: String,
    val lastActivity: String,
    val pinned: Boolean,
    val archived: Boolean,
    val trashed: Boolean,
) {
    val ref get() = Ref(provider, id)
    val label get() = customTitle.ifBlank { title }.ifBlank { id.take(8) }
}

data class Nest(val child: Ref, val parent: Ref)

data class SidebarData(val nests: List<Nest> = emptyList(), val worktrees: Map<String, String> = emptyMap())

/** A session whose CLI runs in GodCLI now: "working", "waiting" or "idle". */
data class LiveSession(val ref: Ref, val state: String)

data class ImageRef(val data: String, val mediaType: String, val path: String, val url: String)

data class FileRef(val path: String, val name: String)

data class Message(
    val id: String,
    val timestamp: String,
    val provider: String,
    val kind: String,
    val role: String = "",
    val content: String = "",
    val images: List<ImageRef> = emptyList(),
    val files: List<FileRef> = emptyList(),
    val isError: Boolean = false,
    val isCompactSummary: Boolean = false,
    val isCommand: Boolean = false,
)

data class Page(val messages: List<Message>, val total: Int, val hasMore: Boolean)

data class PermissionRequest(
    val id: String,
    val provider: String,
    val sessionId: String,
    val toolName: String,
    val input: JSONObject,
    val createdAt: String,
)

data class Option(val label: String, val description: String)

data class Question(val question: String, val header: String, val options: List<Option>, val multiSelect: Boolean)

data class Answered(val id: String, val questions: List<Question>, val answers: Map<String, String>, val askedAt: String)

/** A question read from a CLI's screen. */
data class ScreenPrompt(
    val approval: Boolean,
    val title: String,
    val lines: List<String>,
    val options: List<Option>,
    val selected: Int,
    val input: Boolean,
    val links: List<String>,
)

/** A question the CLI asks in its terminal that the chat can answer: kind "trust" or "prompt". */
data class TerminalQuestion(val id: String, val kind: String, val folder: String, val prompt: ScreenPrompt?)

data class UsageWindow(
    val kind: String,
    val model: String,
    val usedPercent: Double,
    val windowMinutes: Long,
    val resetsAt: String,
    val passed: Boolean,
)

data class Usage(
    val status: String,
    val plan: String,
    val windows: List<UsageWindow>,
    val stale: Boolean,
)

/** An upload, as POST /api/assets answers. */
data class Asset(val name: String, val path: String, val url: String, val mediaType: String)

data class SendResult(val provider: String, val sessionId: String)

/** What /api/fs/stat says of a file that exists. */
data class FileEntry(val path: String, val size: Long, val mtime: Long)

sealed interface ServerEvent {
    data class Messages(val ref: Ref, val messages: List<Message>) : ServerEvent
    data class Permission(val request: PermissionRequest) : ServerEvent
    data class PermissionResolved(val id: String) : ServerEvent
    data class Activity(val ref: Ref, val state: String, val error: String, val closed: Boolean) : ServerEvent
    data class SessionStarted(val ref: Ref, val previousSessionId: String) : ServerEvent
    data class Attention(val ref: Ref, val cwd: String, val reason: String, val question: TerminalQuestion?) : ServerEvent
    data object CatalogChanged : ServerEvent
}

fun baseName(path: String): String = path.split('/', '\\').lastOrNull { it.isNotEmpty() } ?: path

/** JSONObject.optString gives "null" for a JSON null. */
internal fun JSONObject.text(name: String): String = if (isNull(name)) "" else optString(name)

internal fun <T> JSONArray?.map(read: (JSONObject) -> T): List<T> =
    if (this == null) emptyList() else (0 until length()).mapNotNull { index -> optJSONObject(index)?.let(read) }

internal fun JSONArray?.strings(): List<String> =
    if (this == null) emptyList() else (0 until length()).map { optString(it) }

object Json {
    fun project(o: JSONObject) = Project(
        o.text("path"), o.text("name"), o.text("customName"), o.text("lastActivity"),
        o.optBoolean("pinned"), o.optBoolean("archived"), o.optLong("trashedAt") > 0,
    )

    fun session(o: JSONObject) = Session(
        o.text("provider"), o.text("id"), o.text("title"), o.text("customTitle"), o.text("cwd"), o.text("lastActivity"),
        o.optBoolean("pinned"), o.optBoolean("archived"), o.optLong("trashedAt") > 0,
    )

    private fun ref(o: JSONObject) = Ref(o.text("provider"), o.text("sessionId"))

    fun sidebar(o: JSONObject): SidebarData {
        val worktrees = o.optJSONObject("worktrees")
        return SidebarData(
            o.optJSONArray("nests").map { Nest(ref(it), ref(it.optJSONObject("parent") ?: JSONObject())) },
            worktrees?.keys()?.asSequence()?.associateWith { worktrees.text(it) }.orEmpty(),
        )
    }

    fun live(o: JSONObject): List<LiveSession> = o.optJSONArray("sessions").map { LiveSession(ref(it), it.text("state")) }

    fun message(o: JSONObject) = Message(
        id = o.text("id"),
        timestamp = o.text("timestamp"),
        provider = o.text("provider"),
        kind = o.text("kind"),
        role = o.text("role"),
        content = o.text("content"),
        images = o.optJSONArray("images").map { ImageRef(it.text("data"), it.text("mediaType"), it.text("path"), it.text("url")) },
        files = o.optJSONArray("files").map { FileRef(it.text("path"), it.text("name")) },
        isError = o.optBoolean("isError"),
        isCompactSummary = o.optBoolean("isCompactSummary"),
        isCommand = o.text("commandName").isNotEmpty() || o.optBoolean("isLocalCommand") || o.optBoolean("isLocalCommandStdout"),
    )

    fun messages(array: JSONArray?) = array.map(::message)

    fun page(o: JSONObject) = Page(messages(o.optJSONArray("messages")), o.optInt("total"), o.optBoolean("hasMore"))

    fun permission(o: JSONObject) = PermissionRequest(
        o.text("id"), o.text("provider"), o.text("sessionId"), o.text("toolName"), o.optJSONObject("input") ?: JSONObject(), o.text("createdAt"),
    )

    private fun option(o: JSONObject) = Option(o.text("label"), o.text("description"))

    /** The questions of an AskUserQuestion input, loosely read. */
    fun questions(array: JSONArray?): List<Question> = array.map {
        Question(it.text("question"), it.text("header"), it.optJSONArray("options").map(::option), it.optBoolean("multiSelect"))
    }

    fun answered(o: JSONObject): Answered {
        val answers = o.optJSONObject("answers")
        return Answered(
            o.text("id"), questions(o.optJSONArray("questions")),
            answers?.keys()?.asSequence()?.associateWith { answers.text(it) }.orEmpty(), o.text("askedAt"),
        )
    }

    private fun prompt(o: JSONObject) = ScreenPrompt(
        o.optBoolean("approval"), o.text("title"), o.optJSONArray("lines").strings(), o.optJSONArray("options").map(::option),
        o.optInt("selected"), o.optBoolean("input"), o.optJSONArray("links").strings(),
    )

    private fun terminalQuestion(o: JSONObject) =
        TerminalQuestion(o.text("id"), o.text("kind"), o.text("folder"), o.optJSONObject("prompt")?.let(::prompt))

    fun usage(report: JSONObject): Usage {
        val limits = report.optJSONObject("limits") ?: JSONObject()
        return Usage(
            limits.text("status"), limits.text("plan"),
            limits.optJSONArray("windows").map {
                UsageWindow(it.text("kind"), it.text("model"), it.optDouble("usedPercent", 0.0), it.optLong("windowMinutes"), it.text("resetsAt"), it.optBoolean("passed"))
            },
            limits.optBoolean("stale"),
        )
    }

    fun asset(o: JSONObject) = Asset(o.text("name"), o.text("path"), o.text("url"), o.text("mediaType"))

    fun entries(o: JSONObject): List<FileEntry> = o.optJSONArray("entries").map { it }
        .filter { it.text("kind") == "file" }.map { FileEntry(it.text("path"), it.optLong("size"), it.optLong("mtime")) }

    /** One message of /api/events; null for what the app does not follow. */
    fun event(text: String): ServerEvent? {
        val o = try {
            JSONObject(text)
        } catch (_: org.json.JSONException) {
            return null
        }
        val ref = Ref(o.text("provider"), o.text("sessionId"))
        return when (o.text("type")) {
            "messages" -> ServerEvent.Messages(ref, messages(o.optJSONArray("messages")))
            "permission" -> o.optJSONObject("request")?.let { ServerEvent.Permission(permission(it)) }
            "permission_resolved" -> ServerEvent.PermissionResolved(o.text("id"))
            "activity" -> ServerEvent.Activity(ref, o.text("state"), o.text("error"), o.optBoolean("closed"))
            "session_started" -> ServerEvent.SessionStarted(ref, o.text("previousSessionId"))
            "attention" -> ServerEvent.Attention(ref, o.text("cwd"), o.text("reason"), o.optJSONObject("question")?.let(::terminalQuestion))
            "catalog_changed" -> ServerEvent.CatalogChanged
            else -> null
        }
    }
}
