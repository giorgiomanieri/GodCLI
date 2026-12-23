package com.godcli.android

import android.os.Handler
import android.os.Looper
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject

/** 0.5 s, 1 s, 2 s … up to 30 s, as the web interface. */
fun reconnectDelayMs(attempt: Int): Long = minOf(30_000L, 500L shl attempt.coerceIn(0, 6))

/** The upgrade to the events. OkHttp runs no network interceptor on a WebSocket: the cookie goes here. */
fun eventsRequest(api: Api): Request = Request.Builder().url(api.url("/api/events")).header("Cookie", api.cookie).build()

/** The message that says which session the screen shows. */
fun watchMessage(ref: Ref?): String {
    val message = JSONObject().put("type", "watch")
    if (ref != null && ref.id.isNotEmpty()) message.put("provider", ref.provider).put("sessionId", ref.id)
    return message.toString()
}

/**
 * The computer's live events (/api/events): the watched session's new messages,
 * every request for permission and every change of state. Used from the main
 * thread; reconnects by itself while open.
 */
class EventStream(private val api: Api, private val listener: Listener) {
    interface Listener {
        fun onEvent(event: ServerEvent)

        /** Back after a drop: events may have been missed. */
        fun onReconnected()
    }

    private val main = Handler(Looper.getMainLooper())
    private var socket: WebSocket? = null
    private var isOpen = false
    private var isWanted = false
    private var hasOpened = false
    private var attempt = 0
    private var watched: Ref? = null
    private val retry = Runnable { connect() }
    private val client by lazy { api.client.newBuilder().pingInterval(30, java.util.concurrent.TimeUnit.SECONDS).cache(null).build() }

    fun start() {
        isWanted = true
        if (socket == null) connect()
    }

    fun stop() {
        isWanted = false
        main.removeCallbacks(retry)
        socket?.cancel()
        socket = null
        isOpen = false
    }

    fun watch(ref: Ref?) {
        watched = ref
        if (isOpen) socket?.send(watchMessage(ref))
    }

    private fun connect() {
        main.removeCallbacks(retry)
        if (!isWanted || socket != null) return
        socket = client.newWebSocket(eventsRequest(api), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) = onMain(webSocket) {
                isOpen = true
                attempt = 0
                webSocket.send(watchMessage(watched))
                if (hasOpened) listener.onReconnected()
                hasOpened = true
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                val event = Json.event(text) ?: return
                onMain(webSocket) { listener.onEvent(event) }
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(1000, null)
                onMain(webSocket) { dropped() }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) = onMain(webSocket) { dropped() }
        })
    }

    /** Only what the current socket says counts. */
    private fun onMain(from: WebSocket, run: () -> Unit) {
        main.post { if (socket === from) run() }
    }

    private fun dropped() {
        socket = null
        isOpen = false
        if (isWanted) main.postDelayed(retry, reconnectDelayMs(attempt++))
    }
}
