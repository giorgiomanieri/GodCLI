package com.godcli.android

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.net.Uri
import android.util.Base64
import android.webkit.WebView
import androidx.core.content.FileProvider
import androidx.fragment.app.FragmentActivity
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.File
import java.io.IOException
import java.util.concurrent.Executor
import org.json.JSONException
import org.json.JSONObject

/**
 * Puts a picture of the page on the phone's clipboard, to paste in other apps:
 * the WebView cannot copy pictures by itself, and Android's clipboard takes
 * them only as a file an app lends. The page sends it as PNG and gets back
 * 'copied' or 'failed' (src: CopyImageButton.tsx). Only the paired address can reach this.
 */
class WebClipboard(private val activity: FragmentActivity, private val writer: Executor) {
    @SuppressLint("RequiresFeature")
    fun attach(web: WebView, origin: String) {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) return
        WebViewCompat.addWebMessageListener(web, "godcliClipboard", setOf(origin)) { _, message, _, isMainFrame, reply ->
            if (!isMainFrame) return@addWebMessageListener
            val bytes = try {
                Base64.decode(JSONObject(message.data.orEmpty()).getString("data"), Base64.DEFAULT)
            } catch (_: JSONException) {
                null
            } catch (_: IllegalArgumentException) {
                null
            }
            if (bytes == null || bytes.isEmpty() || bytes.size > MAX_BYTES) {
                reply.postMessage("failed")
                return@addWebMessageListener
            }
            writer.execute {
                val picture = save(bytes)
                activity.runOnUiThread {
                    if (picture != null && !activity.isDestroyed) {
                        activity.getSystemService(ClipboardManager::class.java)
                            .setPrimaryClip(ClipData.newUri(activity.contentResolver, "image", picture))
                    }
                    reply.postMessage(if (picture != null) "copied" else "failed")
                }
            }
        }
    }

    /** Only the last one: the clipboard holds one picture. A new name, since an app may keep the address of the one before. */
    private fun save(bytes: ByteArray): Uri? = try {
        val folder = File(activity.cacheDir, "copied").apply { mkdirs() }
        folder.listFiles()?.forEach { it.delete() }
        val file = File(folder, "image-${System.currentTimeMillis()}.png")
        file.writeBytes(bytes)
        FileProvider.getUriForFile(activity, "${activity.packageName}.files", file)
    } catch (_: IOException) {
        null
    }

    private companion object {
        /** Far above any picture in the chat, which redrawn as PNG grows a lot. */
        const val MAX_BYTES = 64 * 1024 * 1024
    }
}
