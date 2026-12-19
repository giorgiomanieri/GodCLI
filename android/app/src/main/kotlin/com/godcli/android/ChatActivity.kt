package com.godcli.android

import android.Manifest
import android.annotation.SuppressLint
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.net.ConnectivityManager
import android.net.Network
import android.net.Uri
import android.net.http.SslError
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.webkit.CookieManager
import android.webkit.PermissionRequest
import android.webkit.RenderProcessGoneDetail
import android.webkit.SslErrorHandler
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.TextView
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.Lifecycle
import java.io.IOException
import java.util.concurrent.Executors
import org.json.JSONObject

/**
 * GodCLI's page from the paired computer, with what a page cannot do by
 * itself. It opens nothing but that address; every other link goes to the
 * browser. The pairing is never given up here, whatever the computer answers.
 */
class ChatActivity : FragmentActivity() {
    private enum class Shown { LOADING, PAGE, OFFLINE, DISCONNECTED }

    private lateinit var pairing: Pairing
    private val main = Handler(Looper.getMainLooper())
    private val background = Executors.newSingleThreadExecutor()
    // Its own: a download must not hold back the checks on the computer.
    private val updates = Executors.newSingleThreadExecutor()
    private val downloads = WebDownloads(this)
    private val files = FilePicker(this)
    private val dictation = Dictation(this)
    private val photos = SharedPhotos(this, updates)
    private val clipboard = WebClipboard(this, updates)
    private val fullScreen = VideoFullScreen(this)
    private var web: WebView? = null
    private var popup: WebView? = null

    private var shown = Shown.LOADING
    private var hasFailed = false
    private var isChecking = false
    private var attempt = 0
    private val retry = Runnable { check() }
    private var isLocked = false
    private var isAskingToUnlock = false
    private var isRegisteredForPush = false
    /** From a notification tapped while there was no page to show it in. */
    private var requested: Intent? = null
    // The page does not learn by itself that the phone was disconnected on the computer.
    private val pulse = object : Runnable {
        override fun run() {
            if (shown == Shown.PAGE) check()
            main.postDelayed(this, PULSE_MS)
        }
    }

    private val unlock = AppLock.register(this) { isConfirmed ->
        isAskingToUnlock = false
        if (isConfirmed) isLocked = false
        showNotice()
        if (isConfirmed) {
            askForNotifications()
            deliverPhotos()
            clearSeenNotifications()
        }
    }
    // Refused or not, the app's settings say where things stand.
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    private var microphoneRequest: PermissionRequest? = null
    private val microphonePermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { isGranted ->
        microphoneRequest?.run { if (isGranted) grant(arrayOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE)) else deny() }
        microphoneRequest = null
    }

    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            main.post { if (shown == Shown.OFFLINE) check() }
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val saved = PairingStore(this).load()
        if (saved == null) {
            startActivity(Intent(this, PairActivity::class.java))
            finish()
            return
        }
        pairing = saved
        // Opened again from the recent apps, Android repeats the old intent.
        if (savedInstanceState == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0) photos.take(intent)
        setContentView(R.layout.activity_chat)
        keepClearOfSystem(findViewById(R.id.root))
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                val page = web
                if (fullScreen.isShown) fullScreen.hide()
                else if (shown == Shown.PAGE && page?.canGoBack() == true) page.goBack() else moveTaskToBack(true)
            }
        })
        createWeb()
        open(requestedPath(intent) ?: "/")
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        if (web == null) return
        photos.take(intent)
        deliverPhotos()
        val path = requestedPath(intent) ?: return
        if (shown == Shown.PAGE) goTo(path, intent) else requested = intent
    }

    /** Without the page, or while the app is locked, they wait. */
    private fun deliverPhotos() {
        if (!isLocked && shown == Shown.PAGE) photos.deliver()
    }

    /** The person is at the app: what it shows needs no notification any more. */
    private fun clearSeenNotifications() {
        if (!isLocked && shown == Shown.PAGE && hasWindowFocus()) Notifications.clearSeen(this, web?.url?.let(Uri::parse)?.takeIf(::isPaired)?.path)
    }

    /** At every return to the app, also from the notifications pulled down over it. */
    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) clearSeenNotifications()
    }

    /** For one that arrived with the session already open. */
    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        if (event.actionMasked == MotionEvent.ACTION_DOWN) clearSeenNotifications()
        return super.dispatchTouchEvent(event)
    }

    private fun requestedPath(intent: Intent): String? =
        intent.getStringExtra(Notifications.SESSION_EXTRA)?.let(NotificationTarget::path)

    /** As the browser's own notifications do, so the page keeps what is open in it. Loads the address if it does not listen yet. */
    private fun goTo(path: String, intent: Intent) {
        val message = JSONObject()
            .put("type", "notification:navigate")
            .put("sessionId", path.substringAfter("/session/", ""))
            .put("provider", intent.getStringExtra(Notifications.PROVIDER_EXTRA).orEmpty())
        web?.evaluateJavascript("navigator.serviceWorker?.dispatchEvent(new MessageEvent('message', { data: $message })); location.pathname") { current ->
            if (current != "\"$path\"") open(path)
        }
    }

    override fun onStart() {
        super.onStart()
        if (web == null) return
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networkCallback)
        if (!isAskingToUnlock && AppLock.isNeededNow(this)) {
            isLocked = true
            showNotice()
            askToUnlock()
        }
        hideFromRecents(AppLock.isEnabled(this))
        // The phone may have been disconnected meanwhile, or the computer be back.
        if (shown != Shown.LOADING) check()
        main.postDelayed(pulse, PULSE_MS)
        lookForUpdate()
    }

    /** Asks before it installs: Android closes the app to replace it. */
    private fun lookForUpdate() {
        val update = AppUpdate(applicationContext)
        updates.execute {
            val apk = update.fetch() ?: return@execute
            main.post {
                if (isFinishing || isLocked || !lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) return@post
                update.offer(this, apk, updates)
            }
        }
    }

    override fun onStop() {
        super.onStop()
        if (web == null) return
        if (!isLocked) AppLock.rememberLeaving()
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networkCallback)
        main.removeCallbacks(retry)
        main.removeCallbacks(pulse)
        CookieManager.getInstance().flush()
    }

    override fun onDestroy() {
        super.onDestroy()
        main.removeCallbacksAndMessages(null)
        background.shutdownNow()
        updates.shutdown()
        popup?.destroy()
        web?.destroy()
    }

    private fun askToUnlock() {
        val question = AppLock.question(this) ?: return
        isAskingToUnlock = true
        unlock.launch(question)
    }

    /** Keeps a locked chat out of the list of recent apps. */
    private fun hideFromRecents(isHidden: Boolean) {
        if (Build.VERSION.SDK_INT >= 33) {
            setRecentsScreenshotEnabled(!isHidden)
        } else {
            window.setFlags(if (isHidden) WindowManager.LayoutParams.FLAG_SECURE else 0, WindowManager.LayoutParams.FLAG_SECURE)
        }
    }

    private fun askForNotifications() {
        if (shown != Shown.PAGE || isLocked) return
        if (Build.VERSION.SDK_INT >= 33 && Notifications.shouldAsk(this)) notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
    }

    private fun open(path: String) {
        show(Shown.LOADING)
        hasFailed = false
        CookieManager.getInstance().setCookie(pairing.origin, "${PcClient.COOKIE_NAME}=${pairing.key}; Path=/; Secure; HttpOnly; SameSite=Strict")
        web?.loadUrl(pairing.origin + path)
    }

    /** Asks the computer where things stand, and shows it. After a failed page it waits before loading it again. */
    private fun check(hasJustFailed: Boolean = false) {
        main.removeCallbacks(retry)
        if (isChecking) return
        isChecking = true
        background.execute {
            val state = PcClient(pairing.origin, pairing.key).check()
            main.post {
                isChecking = false
                // Another pairing may have taken this one's place meanwhile.
                if (isDestroyed) return@post
                if (state is PcState.Reachable && !isRegisteredForPush) {
                    isRegisteredForPush = true
                    Notifications.register(this, state.vapidPublicKey)
                }
                when (state) {
                    is PcState.Reachable -> if (hasJustFailed) goOffline() else if (shown != Shown.PAGE) reload()
                    PcState.Disconnected -> show(Shown.DISCONNECTED)
                    // An open page waits by itself, with what the person was writing.
                    PcState.Unreachable -> if (shown != Shown.PAGE) goOffline()
                }
            }
        }
    }

    private fun reload() {
        val path = web?.url?.let(Uri::parse)?.takeIf(::isPaired)?.path
        open(requested?.let(::requestedPath) ?: path ?: "/")
        requested = null
    }

    private fun goOffline() {
        show(Shown.OFFLINE)
        main.removeCallbacks(retry)
        if (lifecycle.currentState.isAtLeast(androidx.lifecycle.Lifecycle.State.STARTED)) main.postDelayed(retry, retryDelayMs(attempt))
        attempt += 1
    }

    private fun show(next: Shown) {
        shown = next
        showNotice()
    }

    private fun showNotice() {
        val notice = findViewById<View>(R.id.notice)
        val primary = findViewById<Button>(R.id.primary)
        val secondary = findViewById<Button>(R.id.secondary)
        val (title, text) = when {
            isLocked -> R.string.locked_title to null
            shown == Shown.OFFLINE -> R.string.offline_title to R.string.offline_text
            shown == Shown.DISCONNECTED -> R.string.gone_title to R.string.gone_text
            else -> null to null
        }
        val hasNotice = isLocked || shown != Shown.PAGE
        notice.visibility = if (hasNotice) View.VISIBLE else View.GONE
        // Out of reach of the keyboard and of screen readers too.
        findViewById<View>(R.id.page).visibility = if (isLocked) View.INVISIBLE else View.VISIBLE
        findViewById<View>(R.id.progress).visibility = if (isLocked || shown == Shown.DISCONNECTED) View.GONE else View.VISIBLE
        findViewById<TextView>(R.id.title).text = title?.let(::getString)
        findViewById<TextView>(R.id.text).text = text?.let(::getString)
        primary.visibility = if (title == null) View.GONE else View.VISIBLE
        secondary.visibility = if (title == null || isLocked) View.GONE else View.VISIBLE
        when {
            isLocked -> {
                primary.setText(R.string.unlock)
                primary.setOnClickListener { askToUnlock() }
            }
            shown == Shown.DISCONNECTED -> {
                primary.setText(R.string.pair_again)
                primary.setOnClickListener { startActivity(Intent(this, PairActivity::class.java)) }
                secondary.setText(R.string.retry)
                secondary.setOnClickListener { check() }
            }
            else -> {
                primary.setText(R.string.retry)
                primary.setOnClickListener { check() }
                secondary.setText(R.string.settings)
                secondary.setOnClickListener { openSettings() }
            }
        }
        if (hasNotice) colorBars(window, findViewById(R.id.root), getColor(R.color.background))
    }

    private fun openSettings() = startActivity(Intent(this, SettingsActivity::class.java))

    private fun isPaired(url: Uri) = url.scheme == "https" && url.host == pairing.host && (url.port == -1 || url.port == 443)

    /** Opens a link outside the app, if it is of a kind that can do nothing here. */
    private fun openOutside(url: Uri) {
        if (url.scheme !in setOf("https", "http", "mailto")) return
        try {
            startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, R.string.no_app, Toast.LENGTH_LONG).show()
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun createWeb() {
        WebView.setWebContentsDebuggingEnabled(applicationInfo.flags and ApplicationInfo.FLAG_DEBUGGABLE != 0)
        val page = WebView(this)
        page.setBackgroundColor(Color.TRANSPARENT)
        page.settings.run {
            javaScriptEnabled = true
            domStorageEnabled = true
            mediaPlaybackRequiresUserGesture = false
            allowFileAccess = false
            allowContentAccess = false
            setSupportMultipleWindows(true)
            setGeolocationEnabled(false)
            userAgentString += " GodCLI-Android/${BuildConfig.VERSION_CODE}"
        }
        CookieManager.getInstance().setAcceptThirdPartyCookies(page, false)
        page.webViewClient = PageClient()
        page.webChromeClient = PageChrome()
        downloads.attach(page, pairing.origin)
        dictation.attach(page, pairing.origin)
        photos.attach(page, pairing.origin, ::deliverPhotos)
        clipboard.attach(page, pairing.origin)
        findViewById<ViewGroup>(R.id.page).run {
            removeAllViews()
            addView(page, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        }
        web = page
    }

    private companion object {
        const val PULSE_MS = 30_000L
    }

    private inner class PageClient : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
            if (isPaired(request.url)) return false
            if (!request.isForMainFrame) return request.url.scheme !in setOf("https", "blob", "about", "data")
            // The link in GodCLI's own settings.
            if (request.url.toString() == "godcli://settings") openSettings() else openOutside(request.url)
            return true
        }

        override fun onPageStarted(view: WebView, url: String, favicon: Bitmap?) {
            downloads.reset()
            dictation.reset()
            photos.reset()
        }

        /** Also when the page changes session by itself, without loading. */
        override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) = clearSeenNotifications()

        override fun onPageFinished(view: WebView, url: String) {
            if (hasFailed || shown == Shown.DISCONNECTED) return
            // While the computer is off Cloudflare answers with a page of its own.
            view.evaluateJavascript("document.getElementById('root') && getComputedStyle(document.body).backgroundColor") { color ->
                if (hasFailed || shown == Shown.DISCONNECTED || isDestroyed) return@evaluateJavascript
                if (color == "null") {
                    hasFailed = true
                    if (shown == Shown.PAGE) show(Shown.LOADING)
                    check(hasJustFailed = true)
                    return@evaluateJavascript
                }
                attempt = 0
                show(Shown.PAGE)
                if (!isRegisteredForPush) check()
                askForNotifications()
                deliverPhotos()
                clearSeenNotifications()
                requested?.let { intent ->
                    requested = null
                    requestedPath(intent)?.let { goTo(it, intent) }
                }
                val parts = Regex("\\d+").findAll(color).map { it.value.toInt() }.toList()
                if (parts.size == 3 && !isLocked) colorBars(window, findViewById(R.id.root), Color.rgb(parts[0], parts[1], parts[2]))
            }
        }

        override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
            if (request.isForMainFrame) fail()
        }

        override fun onReceivedSslError(view: WebView, handler: SslErrorHandler, error: SslError) {
            handler.cancel()
            fail()
        }

        override fun onReceivedHttpError(view: WebView, request: WebResourceRequest, response: WebResourceResponse) {
            if (response.statusCode >= 500 && shown == Shown.LOADING && isPaired(request.url) && request.url.path.orEmpty().startsWith("/assets/")) {
                // The tunnel went away between the page and its code: what would show is blank.
                fail()
            } else if (response.statusCode == 404 && isPaired(request.url) && request.url.path.orEmpty().startsWith("/api/") && request.url.path != "/api/phones/self") {
                // A paired phone the computer no longer knows gets an empty 404 from every API route: ask it directly.
                check()
            }
        }

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            val path = view.url?.let(Uri::parse)?.takeIf(::isPaired)?.path
            web = null
            view.destroy()
            createWeb()
            open(path ?: "/")
            return true
        }

        private fun fail() {
            hasFailed = true
            goOffline()
        }
    }

    private inner class PageChrome : WebChromeClient() {
        override fun onShowFileChooser(view: WebView, callback: ValueCallback<Array<Uri>>, params: FileChooserParams): Boolean {
            files.show(callback, params)
            return true
        }

        override fun onShowCustomView(view: View, callback: CustomViewCallback) {
            fullScreen.show(view, callback)
        }

        override fun onHideCustomView() {
            fullScreen.hide()
        }

        /** Only the microphone, and only for the paired computer's page. */
        override fun onPermissionRequest(request: PermissionRequest) {
            if (!isPaired(request.origin) || PermissionRequest.RESOURCE_AUDIO_CAPTURE !in request.resources) {
                request.deny()
            } else if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
                request.grant(arrayOf(PermissionRequest.RESOURCE_AUDIO_CAPTURE))
            } else {
                microphoneRequest?.deny()
                microphoneRequest = request
                microphonePermission.launch(Manifest.permission.RECORD_AUDIO)
            }
        }

        /** A link for a new window: its address is known only once something loads it. */
        override fun onCreateWindow(view: WebView, isDialog: Boolean, isUserGesture: Boolean, resultMsg: Message): Boolean {
            if (!isUserGesture) return false
            popup?.destroy()
            val window = WebView(this@ChatActivity)
            window.webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    if (isPaired(request.url)) web?.loadUrl(request.url.toString()) else openOutside(request.url)
                    return true
                }
            }
            popup = window
            (resultMsg.obj as WebView.WebViewTransport).webView = window
            resultMsg.sendToTarget()
            return true
        }
    }
}
