package com.godcli.android

import android.annotation.SuppressLint
import android.net.Uri
import android.provider.DocumentsContract
import android.util.Base64
import android.webkit.WebView
import android.widget.Toast
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
import androidx.fragment.app.FragmentActivity
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.IOException
import java.io.OutputStream
import org.json.JSONException
import org.json.JSONObject

/**
 * Saves the files the page offers. It makes most of them itself, and only the
 * page can read those: it sends them here in pieces, for a place the person
 * chooses. The page can reach nothing else of the app, and only the paired
 * address can reach this.
 */
class WebDownloads(private val activity: FragmentActivity) {
    private class Pending(val reply: JavaScriptReplyProxy, var output: OutputStream? = null, var file: Uri? = null)

    private var pending: Pending? = null
    private val chooser: ActivityResultLauncher<String> =
        activity.registerForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream"), ::onChosen)

    @SuppressLint("RequiresFeature")
    fun attach(web: WebView, origin: String) {
        web.setDownloadListener { _, _, _, _, _ -> fail() }
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER) || !WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) return
        WebViewCompat.addWebMessageListener(web, "godcliDownloads", setOf(origin)) { _, message, _, isMainFrame, reply ->
            try {
                if (isMainFrame) message.data?.let { receive(JSONObject(it), reply) }
            } catch (_: JSONException) {
                reply.postMessage("stop")
            }
        }
        WebViewCompat.addDocumentStartJavaScript(web, SCRIPT, setOf(origin))
    }

    private fun receive(message: JSONObject, reply: JavaScriptReplyProxy) {
        val current = pending
        when (message.optString("type")) {
            "start" -> if (current == null) {
                pending = Pending(reply)
                chooser.launch(message.optString("name").ifBlank { "file" })
            } else {
                reply.postMessage("stop")
            }
            "data" -> try {
                current?.output?.write(Base64.decode(message.getString("data"), Base64.DEFAULT))
                reply.postMessage(if (current?.output == null) "stop" else "go")
            } catch (_: Exception) {
                abandon()
                reply.postMessage("stop")
            }
            "end" -> {
                try { current?.output?.close() } catch (_: IOException) { abandon() }
                pending = null
            }
            "failed" -> abandon()
        }
    }

    private fun onChosen(file: Uri?) {
        val current = pending
        if (current == null) {
            file?.let(::delete)
            return
        }
        if (file == null) {
            pending = null
            current.reply.postMessage("stop")
            return
        }
        current.file = file
        current.output = try { activity.contentResolver.openOutputStream(file) } catch (_: IOException) { null }
        if (current.output == null) abandon()
        current.reply.postMessage(if (current.output == null) "stop" else "go")
    }

    /** The page that was sending a file is gone. Used by ChatActivity when another one starts. */
    fun reset() {
        if (pending != null) abandon()
    }

    /** Leaves no half file that looks whole. */
    private fun abandon() {
        val current = pending
        pending = null
        try { current?.output?.close() } catch (_: IOException) { /* It is being deleted. */ }
        current?.file?.let(::delete)
        fail()
    }

    private fun delete(file: Uri) {
        runCatching { DocumentsContract.deleteDocument(activity.contentResolver, file) }
    }

    private fun fail() = Toast.makeText(activity, R.string.download_failed, Toast.LENGTH_LONG).show()

    private companion object {
        // Pages save a file by pressing a link with `download`, often one that is in no document, and forget it at once.
        val SCRIPT = """
            (() => {
              const bridge = window.godcliDownloads;
              if (!bridge) return;
              const CHUNK = 1 << 20;
              let last = Promise.resolve();
              const send = (message) => new Promise((resolve) => {
                bridge.onmessage = (event) => resolve(event.data === 'go');
                bridge.postMessage(JSON.stringify(message));
              });
              const encode = (blob) => new Promise((resolve, reject) => {
                const reader = new FileReader();
                reader.onload = () => resolve(reader.result.slice(reader.result.indexOf(',') + 1));
                reader.onerror = () => reject(reader.error);
                reader.readAsDataURL(blob);
              });
              const save = (link) => {
                const name = link.download || decodeURIComponent(new URL(link.href).pathname.split('/').pop() || '');
                const content = fetch(link.href).then((response) => { if (!response.ok) throw new Error(response.status); return response.blob(); });
                content.catch(() => undefined);
                last = last.then(async () => {
                  let blob;
                  try { blob = await content; } catch { bridge.postMessage('{"type":"failed"}'); return; }
                  if (!await send({ type: 'start', name })) return;
                  try {
                    for (let at = 0; at < blob.size; at += CHUNK) {
                      if (!await send({ type: 'data', data: await encode(blob.slice(at, at + CHUNK)) })) return;
                    }
                    bridge.postMessage('{"type":"end"}');
                  } catch { bridge.postMessage('{"type":"failed"}'); }
                });
              };
              const isOurs = (link) => link.hasAttribute('download') && (link.protocol === 'blob:' || link.protocol === 'data:' || link.origin === location.origin);
              const click = HTMLAnchorElement.prototype.click;
              HTMLAnchorElement.prototype.click = function () { if (isOurs(this)) save(this); else click.call(this); };
              document.addEventListener('click', (event) => {
                const link = event.target instanceof Element ? event.target.closest('a[download]') : null;
                if (!link || !isOurs(link)) return;
                event.preventDefault();
                save(link);
              }, true);
            })();
        """.trimIndent()
    }
}
