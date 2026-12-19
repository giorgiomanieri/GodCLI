package com.godcli.android

import android.annotation.SuppressLint
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.WebView
import android.widget.Toast
import androidx.fragment.app.FragmentActivity
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.util.Base64
import java.util.concurrent.Executor
import org.json.JSONObject

/** Whether another app lends this as a picture; a plain path could point into this app's own files. */
fun isSharedPhoto(scheme: String?, type: String?): Boolean = scheme == "content" && type?.startsWith("image/") == true

/** A photo as the page reads it (src: usePhoneShare.ts); `remaining` more follow. */
fun photoMessage(name: String, type: String, bytes: ByteArray, remaining: Int): String = JSONObject()
    .put("name", name)
    .put("type", type)
    .put("data", Base64.getEncoder().encodeToString(bytes))
    .put("remaining", remaining)
    .toString()

/**
 * The photos shared with GodCLI from other apps: they wait here until the page is there,
 * which asks for the session and attaches them without sending. Used by ChatActivity.
 */
class SharedPhotos(private val activity: FragmentActivity, private val reader: Executor) {
    private var waiting = emptyList<Uri>()
    private var page: JavaScriptReplyProxy? = null

    /** Keeps what the intent shares, if it shares something. */
    @Suppress("DEPRECATION") // Their replacements need Android 13.
    fun take(intent: Intent) {
        val uris = when (intent.action) {
            Intent.ACTION_SEND -> listOfNotNull(intent.getParcelableExtra<Uri>(Intent.EXTRA_STREAM))
            Intent.ACTION_SEND_MULTIPLE -> intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM).orEmpty()
            else -> return
        }
        val photos = uris.filter { isSharedPhoto(it.scheme, typeOf(it)) }
        if (photos.size < uris.size || uris.isEmpty()) Toast.makeText(activity, R.string.share_failed, Toast.LENGTH_LONG).show()
        waiting = waiting + photos
    }

    @SuppressLint("RequiresFeature")
    fun attach(web: WebView, origin: String, onPageReady: () -> Unit) {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) return
        WebViewCompat.addWebMessageListener(web, "godcliShare", setOf(origin)) { _, message, _, isMainFrame, proxy ->
            if (!isMainFrame) return@addWebMessageListener
            page = proxy.takeIf { message.data == "ready" }
            if (page != null) onPageReady()
        }
    }

    /** The page is gone. Used by ChatActivity when another one starts. */
    fun reset() {
        page = null
    }

    /** Hands the photos to the page; without one they keep waiting. */
    @SuppressLint("RequiresFeature")
    fun deliver() {
        val target = page ?: return
        val photos = waiting
        waiting = emptyList()
        photos.forEachIndexed { index, uri ->
            reader.execute {
                val bytes = read(uri)
                val message = photoMessage(nameOf(uri), typeOf(uri) ?: "image/jpeg", bytes ?: ByteArray(0), photos.size - 1 - index)
                activity.runOnUiThread {
                    if (bytes == null) Toast.makeText(activity, R.string.share_failed, Toast.LENGTH_LONG).show()
                    target.postMessage(message)
                }
            }
        }
    }

    /** Null when the other app does not let it be read. Stops just over the chat's limit: the chat then says it is too large. */
    private fun read(uri: Uri): ByteArray? = try {
        activity.contentResolver.openInputStream(uri)?.use { input ->
            val bytes = ByteArrayOutputStream()
            val buffer = ByteArray(64 * 1024)
            while (bytes.size() <= MAX_BYTES) {
                val count = input.read(buffer)
                if (count < 0) break
                bytes.write(buffer, 0, count)
            }
            bytes.toByteArray()
        }
    } catch (_: IOException) {
        null
    } catch (_: SecurityException) {
        null
    }

    private fun typeOf(uri: Uri): String? = try {
        activity.contentResolver.getType(uri)
    } catch (_: SecurityException) {
        null
    }

    private fun nameOf(uri: Uri): String = try {
        activity.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { if (it.moveToFirst()) it.getString(0) else null }
    } catch (_: RuntimeException) {
        // The other app's own code answers: whatever goes wrong there, the photo still has a name.
        null
    } ?: "photo.jpg"

    private companion object {
        /** MAX_CHAT_ATTACHMENT_SIZE_BYTES in src/shared/constants.ts. */
        const val MAX_BYTES = 10 * 1024 * 1024
    }
}
