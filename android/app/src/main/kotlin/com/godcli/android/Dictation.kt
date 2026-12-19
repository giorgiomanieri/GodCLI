package com.godcli.android

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Intent
import android.speech.RecognizerIntent
import android.webkit.WebView
import androidx.activity.result.contract.ActivityResultContracts
import androidx.fragment.app.FragmentActivity
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature

/**
 * Writes down what the person says with the phone's own speech recognition.
 * The page finds `godcliDictation` only where the phone has one, and gets back
 * the text: empty when the person gave up (src: usePhoneDictation.ts).
 */
class Dictation(private val activity: FragmentActivity) {
    private var reply: JavaScriptReplyProxy? = null
    private val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
        .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
    private val recognizer = activity.registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        answer(result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull().orEmpty())
    }

    @SuppressLint("RequiresFeature")
    fun attach(web: WebView, origin: String) {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER) || intent.resolveActivity(activity.packageManager) == null) return
        WebViewCompat.addWebMessageListener(web, "godcliDictation", setOf(origin)) { _, _, _, isMainFrame, proxy ->
            if (!isMainFrame || reply != null) return@addWebMessageListener
            reply = proxy
            try {
                recognizer.launch(intent)
            } catch (_: ActivityNotFoundException) {
                answer("")
            }
        }
    }

    /** The page that asked is gone. Used by ChatActivity when another one starts. */
    fun reset() {
        reply = null
    }

    @SuppressLint("RequiresFeature")
    private fun answer(text: String) {
        reply?.postMessage(text)
        reply = null
    }
}
