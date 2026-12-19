package com.godcli.android

import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import org.json.JSONException
import org.json.JSONObject

/** Whether the computer can be used now. Only [Disconnected] means that this phone's key is no longer good. */
sealed interface PcState {
    data class Reachable(val vapidPublicKey: String) : PcState
    data object Unreachable : PcState
    data object Disconnected : PcState
}

sealed interface ClaimResult {
    data class Paired(val key: String) : ClaimResult
    data object CodeRefused : ClaimResult
    data object Unreachable : ClaimResult
}

/** How long to wait before the next attempt to reach the computer: 2, 4, 8, then 15 seconds. */
fun retryDelayMs(attempt: Int): Long = minOf(2_000L shl attempt.coerceAtMost(3), 15_000L)

/** The app's own calls to GodCLI; everything else goes through its page. They block: not for the main thread. */
class PcClient(private val origin: String, private val key: String?) {
    private class Answer(val status: Int, val body: String)

    fun check(): PcState {
        val answer = call("GET", "/api/phones/self") ?: return PcState.Unreachable
        // To a key it does not know, GodCLI answers as if nothing were here.
        if (answer.status == 404 && answer.body.isEmpty()) return PcState.Disconnected
        val vapidPublicKey = answer.data()?.optString("vapidPublicKey").orEmpty()
        return if (vapidPublicKey.isEmpty()) PcState.Unreachable else PcState.Reachable(vapidPublicKey)
    }

    /** Exchanges the code of the QR for this phone's key. */
    fun claim(code: String, name: String): ClaimResult {
        val answer = call("POST", "/api/phones/claim", JSONObject().put("code", code).put("name", name)) ?: return ClaimResult.Unreachable
        if (answer.body.contains("PHONE_CODE_INVALID") || answer.body.contains("PHONE_TOO_MANY_ATTEMPTS")) return ClaimResult.CodeRefused
        val newKey = answer.data()?.optString("key").orEmpty()
        return if (newKey.isEmpty()) ClaimResult.Unreachable else ClaimResult.Paired(newKey)
    }

    /**
     * Tells the computer where this phone receives its notifications, and the keys to encrypt them with.
     * `canDismiss`: this app removes a notification when the computer says it was seen there.
     */
    fun registerPush(endpoint: String, p256dh: String, auth: String): Boolean {
        val keys = JSONObject().put("p256dh", p256dh).put("auth", auth)
        return call("PUT", "/api/phones/push", JSONObject().put("endpoint", endpoint).put("keys", keys).put("canDismiss", true))?.status == 200
    }

    private fun Answer.data(): JSONObject? = try {
        if (status == 200) JSONObject(body).optJSONObject("data") else null
    } catch (_: JSONException) {
        null
    }

    private fun call(method: String, path: String, body: JSONObject? = null): Answer? {
        val connection = URL(origin + path).openConnection() as HttpURLConnection
        return try {
            connection.requestMethod = method
            connection.connectTimeout = 10_000
            connection.readTimeout = 15_000
            // A redirect can only come from something between here and the computer.
            connection.instanceFollowRedirects = false
            connection.useCaches = false
            key?.let { connection.setRequestProperty("Cookie", "$COOKIE_NAME=$it") }
            if (body != null) {
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/json")
                connection.outputStream.use { it.write(body.toString().toByteArray()) }
            }
            val status = connection.responseCode
            val stream = if (status >= 400) connection.errorStream else connection.inputStream
            Answer(status, stream?.use { it.reader().readText() }.orEmpty())
        } catch (_: IOException) {
            null
        } finally {
            connection.disconnect()
        }
    }

    companion object {
        const val COOKIE_NAME = "godcli_phone"
    }
}
