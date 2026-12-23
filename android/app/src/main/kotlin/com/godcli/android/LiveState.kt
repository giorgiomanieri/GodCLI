package com.godcli.android

/** A question the terminal of a session asks (event "attention"). */
data class Attention(val cwd: String, val reason: String, val question: TerminalQuestion?)

/**
 * Which sessions run on the computer and which wait in their terminal, kept
 * from GET /api/sidebar/live and the events (web/src/sidebarState.ts, terminals.ts).
 */
class LiveState {
    /** Session key to "working", "waiting" or "idle". */
    val live = HashMap<String, String>()
    val attention = HashMap<String, Attention>()

    fun load(sessions: List<LiveSession>) {
        live.clear()
        sessions.forEach { live[it.ref.key] = it.state }
    }

    /** True when something the screen shows may have changed. */
    fun apply(event: ServerEvent): Boolean = when (event) {
        is ServerEvent.Activity -> {
            val key = event.ref.key
            // Once the CLI works, the question in its terminal has been answered.
            val cleared = (event.state == "working" || (event.ref.provider == "codex" && event.state == "idle")) && attention.remove(key) != null
            val before = live[key]
            if (event.closed) live.remove(key) else live[key] = event.state
            cleared || before != live[key]
        }
        is ServerEvent.SessionStarted -> {
            val previous = event.previousSessionId.takeIf { it.isNotEmpty() && it != event.ref.id }?.let { Ref(event.ref.provider, it).key }
            val moved = previous?.let(live::remove)
            previous?.let(attention::remove)
            live[event.ref.key] = moved ?: live[event.ref.key] ?: "idle"
            true
        }
        is ServerEvent.Attention -> {
            if (event.ref.id.isEmpty()) {
                false
            } else {
                attention[event.ref.key] = Attention(event.cwd, event.reason, event.question)
                true
            }
        }
        // Codex writes the command it asks to run while it asks: its question stays.
        is ServerEvent.Messages -> {
            val waiting = attention[event.ref.key]
            waiting != null && (event.ref.provider != "codex" || waiting.question == null) && attention.remove(event.ref.key) != null
        }
        else -> false
    }
}
