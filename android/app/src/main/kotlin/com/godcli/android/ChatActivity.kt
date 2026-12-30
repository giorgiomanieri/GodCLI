package com.godcli.android

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Environment
import android.os.Handler
import android.os.Looper
import android.speech.RecognizerIntent
import android.provider.MediaStore
import android.text.TextUtils
import android.util.Base64
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.WindowManager
import android.view.inputmethod.InputMethodManager
import android.webkit.MimeTypeMap
import android.widget.Button
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.FileProvider
import androidx.core.view.GravityCompat
import androidx.drawerlayout.widget.DrawerLayout
import androidx.lifecycle.Lifecycle
import java.io.File
import java.io.IOException
import java.util.concurrent.Executors

/**
 * The chat with the paired computer: one session on screen, the others in the
 * bar at the side. The pairing is never given up here, whatever the computer answers.
 */
class ChatActivity : LookActivity(), ChatController.Host, SidebarController.Host, Viewer.Host, Composer.Host {
    private enum class Shown { LOADING, CHAT, OFFLINE, DISCONNECTED }

    private lateinit var pairing: Pairing
    private val main = Handler(Looper.getMainLooper())
    private val checks = Executors.newSingleThreadExecutor()
    private val work = Executors.newFixedThreadPool(3)
    private val uploads = Executors.newFixedThreadPool(2)
    // Its own: a download must not hold back the checks on the computer.
    private val updates = Executors.newSingleThreadExecutor()

    override val context: Context get() = this
    override val worker get() = work
    override lateinit var api: Api
    override lateinit var pictures: Pictures
    override val markdown by lazy { MarkdownText(this, ::openLink) }

    private val state = LiveState()
    private lateinit var events: EventStream
    private lateinit var chat: ChatController
    private lateinit var sidebar: SidebarController
    private lateinit var composer: Composer
    private lateinit var attachments: Attachments
    private lateinit var viewer: Viewer
    private lateinit var editor: Editor
    private lateinit var sheet: Sheet
    private lateinit var drawer: DrawerLayout
    private lateinit var overlays: FrameLayout
    private lateinit var title: TextView
    private lateinit var light: LightView
    private lateinit var banner: TextView
    private var usage: View? = null
    private var isBuilt = false

    private var shown = Shown.LOADING
    private var isChecking = false
    private var attempt = 0
    private val retry = Runnable { check() }
    private var isLocked = false
    private var isAskingToUnlock = false
    private var isRegisteredForPush = false
    /** Photos shared by another app, until there is a session to put them in. */
    private var sharedPhotos = emptyList<Uri>()
    private val drafts = HashMap<String, String>()

    // The events do not say that the phone was disconnected on the computer.
    private val pulse = object : Runnable {
        override fun run() {
            if (shown == Shown.CHAT) check()
            main.postDelayed(this, PULSE_MS)
        }
    }

    private val unlock = AppLock.register(this) { isConfirmed ->
        isAskingToUnlock = false
        if (isConfirmed) isLocked = false
        showNotice()
        if (isConfirmed) {
            askForNotifications()
            attachShared()
            clearSeenNotifications()
        }
    }
    // Refused or not, the app's settings say where things stand.
    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) {}

    /** The phone's own dictation: no permission of ours, the text lands in the box. */
    private val dictation = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val said = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()
        if (result.resultCode == RESULT_OK && !said.isNullOrBlank()) composer.addSpoken(said)
    }

    private var toSave: File? = null
    private val saveAs = registerForActivityResult(ActivityResultContracts.CreateDocument("*/*")) { target ->
        val source = toSave
        toSave = null
        if (target == null || source == null) return@registerForActivityResult
        work.execute {
            val isSaved = try {
                contentResolver.openOutputStream(target)?.use { out -> source.inputStream().use { it.copyTo(out) } } != null
            } catch (_: IOException) {
                false
            }
            main.post { toast(if (isSaved) R.string.saved_elsewhere else R.string.download_failed) }
        }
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
        removeWebData()
        setContentView(R.layout.activity_chat)
        keepClearOfSystem(findViewById(R.id.root)) { edges -> viewerFills().also { if (it) viewer.keepClear(edges) } }
        colorBars(window, findViewById(R.id.root), getColor(R.color.background))
        build()
        attachments.restore(savedInstanceState?.getString(PHOTO_STATE))
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() = goBack()
        })
        // Opened again from the recent apps, Android repeats the old intent.
        val isFresh = savedInstanceState == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0
        if (isFresh) sharedPhotos = attachments.sharedBy(intent)
        val asked = if (isFresh) requestedSession(intent) else null
        if (asked != null) show(asked) else show(lastSession())
        savedInstanceState?.getString(TEXT_STATE)?.let { composer.input.setText(it) }
        showNotice()
    }

    /** What the chat of version 1 left behind, the pairing's cookie with it. */
    private fun removeWebData() {
        val folders = listOf(File(applicationInfo.dataDir, "app_webview"), File(cacheDir, "WebView"))
        work.execute { folders.forEach { it.deleteRecursively() } }
    }

    private fun build() {
        api = Api(pairing.origin, pairing.key, cacheDir)
        pictures = Pictures(api)

        val menu = iconButton(R.drawable.ic_menu, R.string.menu) { drawer.openDrawer(GravityCompat.START) }
        title = label("", 16f, R.color.text, true).apply {
            isSingleLine = true
            ellipsize = TextUtils.TruncateAt.END
        }
        light = LightView(this)
        val header = row(menu, title.sized(0, WRAP, 1f).margins(left = 4, right = 10), light)
        header.setPadding(dp(4), 0, dp(14), 0)
        banner = label(getString(R.string.not_reachable), 13f, R.color.warning).apply {
            setBackgroundColor(getColor(R.color.warning_soft))
            gravity = Gravity.CENTER
            pad(14, 5)
            visibility = View.GONE
        }
        val column = column()
        column.setPadding(dp(14), dp(4), dp(14), dp(16))
        val scroll = ScrollView(this).apply {
            addView(column)
            isFillViewport = false
        }
        chat = ChatController(this, scroll, column, state)
        attachments = Attachments(this, uploads, { api }, { composer.showAttachments() })
        composer = Composer(this, attachments, this)
        val down = iconButton(R.drawable.ic_send, R.string.scroll_bottom, R.color.text, 40) { chat.scrollToBottom() }
        down.rotation = 180f
        down.background = pressable(box(R.color.surface_3, 20f, R.color.border_strong), 20f)
        down.elevation = dp(4).toFloat()
        down.visibility = View.GONE
        chat.onAway = { down.visibility = if (it) View.VISIBLE else View.GONE }
        val body = FrameLayout(this).apply {
            addView(scroll, FrameLayout.LayoutParams(MATCH, MATCH))
            addView(down, FrameLayout.LayoutParams(dp(40), dp(40), Gravity.BOTTOM or Gravity.END).apply { setMargins(0, 0, dp(14), dp(10)) })
        }
        val page = column(
            header,
            View(this).apply { setBackgroundColor(getColor(R.color.border)) }.sized(MATCH, dp(1)),
            banner.sized(MATCH),
            body.sized(MATCH, 0, 1f),
            composer.view.sized(MATCH),
        )
        page.setBackgroundColor(getColor(R.color.background))

        sidebar = SidebarController(this, state)
        val width = minOf(dp(318), resources.displayMetrics.widthPixels - dp(48))
        drawer = DrawerLayout(this).apply {
            addView(page, DrawerLayout.LayoutParams(MATCH, MATCH))
            addView(sidebar.view, DrawerLayout.LayoutParams(width, MATCH, Gravity.START))
            addDrawerListener(object : DrawerLayout.SimpleDrawerListener() {
                override fun onDrawerOpened(drawerView: View) {
                    hideKeyboard()
                    sidebar.reload()
                }

                override fun onDrawerClosed(drawerView: View) {
                    sidebar.closeSearch()
                }
            })
        }
        overlays = FrameLayout(this)
        findViewById<FrameLayout>(R.id.page).run {
            addView(drawer, FrameLayout.LayoutParams(MATCH, MATCH))
            addView(overlays, FrameLayout.LayoutParams(MATCH, MATCH))
        }
        viewer = Viewer(this)
        editor = Editor(this)
        sheet = Sheet(this, overlays)
        events = EventStream(api, object : EventStream.Listener {
            override fun onEvent(event: ServerEvent) = take(event)

            override fun onReconnected() {
                sidebar.reload()
                chat.refresh()
            }
        })
        isBuilt = true
    }

    private fun take(event: ServerEvent) {
        state.apply(event)
        chat.onEvent(event)
        sidebar.onEvent(event)
        val ref = chat.session?.ref
        if ((event is ServerEvent.Attention && event.ref == ref) || (event is ServerEvent.Activity && event.ref == ref)) clearSeenNotifications()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        if (!isBuilt) return
        val shared = attachments.sharedBy(intent)
        if (shared.isNotEmpty()) {
            sharedPhotos = sharedPhotos + shared
            closeScreens()
            attachShared()
        }
        requestedSession(intent)?.let {
            closeScreens()
            show(it)
        }
    }

    /** The session a tapped notification is about. */
    private fun requestedSession(intent: Intent): OpenSession? {
        val ref = NotificationTarget.session(
            intent.getStringExtra(Notifications.SESSION_EXTRA),
            intent.getStringExtra(Notifications.PROVIDER_EXTRA),
        ) ?: return null
        return OpenSession(ref, "", "")
    }

    private fun preferences() = getSharedPreferences(LAST_SESSION, MODE_PRIVATE)

    private fun lastSession(): OpenSession? {
        val saved = preferences()
        val id = saved.getString("id", null) ?: return null
        return OpenSession(Ref(saved.getString("provider", null) ?: return null, id), saved.getString("cwd", "").orEmpty(), saved.getString("title", "").orEmpty())
    }

    private fun remember(session: OpenSession) {
        if (session.ref.id.isEmpty()) return
        preferences().edit().putString("provider", session.ref.provider).putString("id", session.ref.id)
            .putString("cwd", session.cwd).putString("title", session.title).apply()
    }

    /** Puts a session on screen, with what was being written in it. */
    private fun show(session: OpenSession?) {
        val old = chat.session
        if (session != null && old != null && old.ref == session.ref && session.ref.id.isNotEmpty()) {
            drawer.closeDrawers()
            attachShared()
            return
        }
        if (old != null) drafts[draftKey(old)] = composer.input.text.toString()
        chat.open(session)
        composer.input.setText(session?.let { drafts[draftKey(it)] }.orEmpty())
        composer.input.setSelection(composer.input.text.length)
        events.watch(session?.ref?.takeIf { it.id.isNotEmpty() })
        drawer.closeDrawers()
        chatChanged()
        if (session != null) {
            remember(session)
            if (session.cwd.isEmpty()) describe(session.ref)
            attachShared()
            clearSeenNotifications()
        }
    }

    private fun draftKey(session: OpenSession) = session.ref.id.ifEmpty { "new:${session.cwd}" }

    private fun describe(ref: Ref) {
        work.execute {
            val found = try {
                api.session(ref)
            } catch (_: IOException) {
                return@execute
            }
            main.post {
                if (chat.session?.ref != ref) return@post
                chat.describe(found)
                chat.session?.let(::remember)
                chatChanged()
            }
        }
    }

    /** Shared photos go to the session on screen; without one they wait, with the list open to choose it. */
    private fun attachShared() {
        if (sharedPhotos.isEmpty() || isLocked || !isBuilt) return
        if (chat.session == null) {
            if (!drawer.isDrawerOpen(GravityCompat.START)) {
                Toast.makeText(this, R.string.share_pick, Toast.LENGTH_LONG).show()
                drawer.openDrawer(GravityCompat.START)
            }
            return
        }
        val photos = sharedPhotos
        sharedPhotos = emptyList()
        photos.forEach(attachments::add)
    }

    /* The chat. */

    override fun chatChanged() {
        val session = chat.session
        val listed = session?.let { sidebar.find(it.ref) }
        title.text = when {
            session == null -> getString(R.string.sessions)
            else -> listed?.label?.ifEmpty { null } ?: session.title.ifEmpty { getString(R.string.new_session) }
        }
        light.light = chat.light
        light.visibility = if (session == null) View.INVISIBLE else View.VISIBLE
        composer.update(session != null, chat.isWorking)
    }

    override fun sessionMoved(session: OpenSession) {
        events.watch(session.ref)
        remember(session)
        chatChanged()
        sidebar.reloadLater(1_500)
    }

    override fun sendFailed(text: String) {
        if (composer.input.text.isEmpty()) composer.input.setText(text)
    }

    override fun apiFailed(error: IOException) {
        // A phone the computer no longer knows gets an empty 404 from every route: ask it directly.
        if (error !is ApiException || error.status == 404) check()
    }

    override fun send(text: String, assets: List<Asset>) = chat.send(text, assets)

    override fun stop() = chat.stop()

    /* The sessions. */

    override val current: Ref? get() = if (isBuilt) chat.session?.ref else null

    override fun openSession(session: Session) {
        sidebar.closeSearch()
        show(OpenSession(session.ref, session.cwd, session.label))
        sidebar.render()
    }

    override fun listsChanged() {
        chat.session?.let { open -> sidebar.find(open.ref)?.let(chat::describe) }
        chat.liveChanged()
        chatChanged()
    }

    override fun newSession(projects: List<Project>) {
        // The open drawer takes Back before this activity does: it is closed first, so Back closes the sheet.
        drawer.closeDrawers()
        hideKeyboard()
        var provider = preferences().getString("newProvider", null) ?: "claude"
        val choices = row()
        fun paint() {
            choices.removeAllViews()
            for ((value, name) in listOf("claude" to "Claude Code", "codex" to "Codex")) {
                val chip = pill(name, value == provider) {
                    provider = value
                    preferences().edit().putString("newProvider", value).apply()
                    paint()
                }
                choices.addView(chip, params(0, WRAP, 1f).apply { marginStart = dp(4); marginEnd = dp(4) })
            }
        }
        paint()
        val list = column(label(getString(R.string.new_session_pick), 13f, R.color.text_muted).apply { pad(12, 6) }, choices)
        for (project in projects) {
            list.addView(
                sheetItem(R.drawable.ic_file, project.label) {
                    sheet.close()
                    show(OpenSession(Ref(provider, ""), project.path, getString(R.string.new_session)))
                    sidebar.render()
                    composer.input.requestFocus()
                },
            )
        }
        sheet.show(list)
    }

    override fun chooseAttachment() {
        hideKeyboard()
        fun choose(open: () -> Unit) {
            sheet.close()
            open()
        }
        sheet.show(
            column(
                sheetItem(R.drawable.ic_camera, getString(R.string.take_photo)) { choose(attachments::takePhoto) },
                sheetItem(R.drawable.ic_image, getString(R.string.photos_videos)) { choose(attachments::pickMedia) },
                sheetItem(R.drawable.ic_file, getString(R.string.file)) { choose(attachments::pickFiles) },
            ),
        )
    }

    override fun openUsage() {
        drawer.closeDrawers()
        closeUsage()
        val screen = UsageScreen(this, api, work, ::closeUsage).view
        usage = screen
        cover(screen)
    }

    private fun closeUsage() {
        usage?.let(::uncover)
        usage = null
    }

    override fun openSettings() = startActivity(Intent(this, SettingsActivity::class.java))

    /* Pictures, videos and links. */

    override fun openMedia(media: List<Media>, index: Int) {
        hideKeyboard()
        viewer.show(media, index)
    }

    override fun openLink(link: String) {
        val scheme = Uri.parse(link).scheme?.lowercase()
        // A drive letter is not a scheme.
        if (scheme != null && scheme.length > 1) {
            if (scheme in setOf("https", "http", "mailto")) openOutside(Uri.parse(link))
            return
        }
        if (link.startsWith("#")) return
        val address: String?
        val path: String
        if (link.startsWith("/api/")) {
            address = link
            path = link.substringBefore('?')
        } else {
            path = decodePercent(link).substringBefore('#').replace(Regex(""":\d+(:\d+)?$"""), "")
            address = fileAddress(path, chat.session?.cwd.orEmpty())
        }
        if (address == null) {
            copy(path)
            return
        }
        val kind = kindOf(path)
        if (kind == FileKind.OTHER) download(Media(address, baseName(path), false)) else openMedia(listOf(Media(address, baseName(path), kind == FileKind.VIDEO)), 0)
    }

    private fun openOutside(url: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, url).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (_: ActivityNotFoundException) {
            toast(R.string.no_app)
        }
    }

    override fun copy(text: String) {
        getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("GodCLI", text))
        // From Android 13 the system says so itself.
        if (Build.VERSION.SDK_INT < 33) toast(R.string.copied)
    }

    override fun toast(text: Int) = Toast.makeText(this, text, Toast.LENGTH_SHORT).show()

    override fun download(media: Media) {
        work.execute {
            val folder = File(cacheDir, "downloads").apply { mkdirs() }
            folder.listFiles()?.forEach { it.delete() }
            val name = downloadName(media.name, media.isVideo)
            val file = File(folder, name)
            try {
                if (media.data.isNotEmpty()) file.writeBytes(Base64.decode(media.data, Base64.DEFAULT)) else api.download(media.address, file)
                if (Build.VERSION.SDK_INT >= 29) {
                    keep(file, name)
                    main.post { toast(R.string.saved) }
                } else {
                    main.post {
                        toSave = file
                        try {
                            saveAs.launch(name)
                        } catch (_: ActivityNotFoundException) {
                            toast(R.string.no_app)
                        }
                    }
                }
            } catch (e: IOException) {
                main.post {
                    toast(R.string.download_failed)
                    apiFailed(e)
                }
            } catch (_: IllegalArgumentException) {
                // Data that is not base64, or a name the device refuses.
                main.post { toast(R.string.download_failed) }
            }
        }
    }

    override fun dictate() {
        val ask = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
        try {
            dictation.launch(ask)
        } catch (_: ActivityNotFoundException) {
            toast(R.string.no_app)
        }
    }

    override fun copyImage(media: Media) = handOver(media) { uri ->
        getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newUri(contentResolver, media.name, uri))
        if (Build.VERSION.SDK_INT < 33) toast(R.string.copied)
    }

    override fun share(media: Media) = handOver(media) { uri ->
        val send = Intent(Intent.ACTION_SEND)
            .setType(contentResolver.getType(uri) ?: if (media.isVideo) "video/*" else "image/*")
            .putExtra(Intent.EXTRA_STREAM, uri)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        send.clipData = ClipData.newUri(contentResolver, media.name, uri)
        startActivity(Intent.createChooser(send, null))
    }

    /** A copy of the file that another app may read. Those of the past days go. */
    private fun handOver(media: Media, then: (Uri) -> Unit) {
        work.execute {
            try {
                val folder = File(cacheDir, "shared").apply { mkdirs() }
                val old = System.currentTimeMillis() - 24 * 60 * 60 * 1000
                folder.listFiles()?.filter { it.lastModified() < old }?.forEach { it.delete() }
                val file = File(folder, downloadName(media.name, media.isVideo))
                if (media.data.isNotEmpty()) file.writeBytes(Base64.decode(media.data, Base64.DEFAULT)) else api.download(media.address, file)
                val uri = FileProvider.getUriForFile(this, "$packageName.files", file)
                main.post { if (!isDestroyed) then(uri) }
            } catch (e: IOException) {
                main.post {
                    toast(R.string.download_failed)
                    apiFailed(e)
                }
            } catch (_: IllegalArgumentException) {
                main.post { toast(R.string.download_failed) }
            }
        }
    }

    /** Into the Downloads folder (Android 10 and later). */
    @androidx.annotation.RequiresApi(29)
    private fun keep(file: File, name: String) {
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, name)
            MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substringAfterLast('.', "").lowercase())?.let { put(MediaStore.Downloads.MIME_TYPE, it) }
            put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS)
        }
        val target = contentResolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, values) ?: throw IOException("not saved")
        (contentResolver.openOutputStream(target) ?: throw IOException("not saved")).use { out -> file.inputStream().use { it.copyTo(out) } }
    }

    override fun editImage(media: Media) {
        work.execute {
            val bitmap = try {
                decodePicture(pictures.bytes(media), 4096)
            } catch (_: IOException) {
                null
            }
            main.post {
                if (isDestroyed) return@post
                if (bitmap == null) {
                    toast(R.string.image_failed)
                } else {
                    editor.show(bitmap, media.name.endsWith(".png", true)) { bytes, type ->
                        viewer.close()
                        attachments.addImage(bytes, type)
                    }
                }
            }
        }
    }

    override fun editAttachment(item: Attachment) {
        val bytes = item.bytes ?: return
        hideKeyboard()
        work.execute {
            val bitmap = decodePicture(bytes, 4096)
            main.post {
                if (isDestroyed) return@post
                if (bitmap == null) toast(R.string.image_failed)
                else editor.show(bitmap, item.type == "image/png") { edited, type -> attachments.addImage(edited, type, item) }
            }
        }
    }

    /* Screens over the chat. */

    override fun cover(view: View) {
        overlays.addView(view, FrameLayout.LayoutParams(MATCH, MATCH))
        paintBars()
    }

    override fun uncover(view: View) {
        overlays.removeView(view)
        paintBars()
    }

    override fun onViewerBars() = paintBars()

    private fun viewerFills() = isBuilt && viewer.isShown && !editor.isShown

    /** The system bars take the colour of the screen on top; a picture has the whole screen. */
    private fun paintBars() {
        val isDark = viewer.isShown || editor.isShown
        val root = findViewById<View>(R.id.root)
        colorBars(window, root, getColor(if (isDark) R.color.black else R.color.background))
        fillScreen(window, root, viewerFills(), viewerFills() && !viewer.hasBars)
    }

    private fun closeScreens() {
        sheet.close()
        editor.close()
        viewer.close()
        closeUsage()
    }

    private fun goBack() {
        when {
            isLocked || shown != Shown.CHAT -> moveTaskToBack(true)
            editor.isShown -> editor.close()
            viewer.isShown -> viewer.close()
            sheet.close() -> Unit
            usage != null -> closeUsage()
            drawer.isDrawerOpen(GravityCompat.START) -> if (!sidebar.closeSearch()) drawer.closeDrawers()
            else -> moveTaskToBack(true)
        }
    }

    private fun hideKeyboard() {
        currentFocus?.let { getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(it.windowToken, 0) }
    }

    /* The computer, the lock and the notifications. */

    /** The person is at the app: what it shows needs no notification any more. */
    private fun clearSeenNotifications() {
        if (isBuilt && !isLocked && shown == Shown.CHAT && hasWindowFocus()) Notifications.clearSeen(this, chat.session?.ref?.id.orEmpty())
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

    override fun onStart() {
        super.onStart()
        if (!isBuilt) return
        getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networkCallback)
        if (!isAskingToUnlock && AppLock.isNeededNow(this)) {
            isLocked = true
            showNotice()
            askToUnlock()
        }
        hideFromRecents(AppLock.isEnabled(this))
        // The phone may have been disconnected meanwhile, or the computer be back.
        check()
        events.start()
        sidebar.reload()
        chat.refresh()
        main.postDelayed(pulse, PULSE_MS)
        lookForUpdate()
    }

    override fun onStop() {
        super.onStop()
        if (!isBuilt) return
        if (!isLocked) AppLock.rememberLeaving()
        getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networkCallback)
        events.stop()
        main.removeCallbacks(retry)
        main.removeCallbacks(pulse)
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        if (!isBuilt) return
        outState.putString(TEXT_STATE, composer.input.text.toString())
        outState.putString(PHOTO_STATE, attachments.state())
    }

    override fun onDestroy() {
        super.onDestroy()
        main.removeCallbacksAndMessages(null)
        if (isBuilt) {
            chat.close()
            sidebar.close()
            events.stop()
            pictures.close()
        }
        checks.shutdownNow()
        work.shutdown()
        uploads.shutdown()
        updates.shutdown()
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
        if (shown != Shown.CHAT || isLocked) return
        if (Build.VERSION.SDK_INT >= 33 && Notifications.shouldAsk(this)) notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
    }

    /** Asks the computer where things stand, and shows it. */
    private fun check() {
        main.removeCallbacks(retry)
        if (isChecking || checks.isShutdown) return
        isChecking = true
        checks.execute {
            val found = PcClient(pairing.origin, pairing.key).check()
            main.post {
                isChecking = false
                // Another pairing may have taken this one's place meanwhile.
                if (isDestroyed) return@post
                when (found) {
                    is PcState.Reachable -> reached(found)
                    PcState.Disconnected -> {
                        events.stop()
                        closeScreens()
                        shown = Shown.DISCONNECTED
                        showNotice()
                    }
                    PcState.Unreachable -> unreached()
                }
            }
        }
    }

    private fun reached(found: PcState.Reachable) {
        if (!isRegisteredForPush) {
            isRegisteredForPush = true
            Notifications.register(this, found.vapidPublicKey)
        }
        attempt = 0
        val wasAway = shown != Shown.CHAT || banner.visibility == View.VISIBLE
        banner.visibility = View.GONE
        if (shown == Shown.CHAT && !wasAway) return
        shown = Shown.CHAT
        showNotice()
        if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
            events.start()
            sidebar.reload()
            chat.refresh()
        }
        askForNotifications()
        attachShared()
        clearSeenNotifications()
    }

    private fun unreached() {
        // An open chat waits by itself, with what the person was writing.
        if (shown == Shown.CHAT) {
            banner.visibility = View.VISIBLE
        } else {
            shown = Shown.OFFLINE
            showNotice()
        }
        if (lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) main.postDelayed(retry, retryDelayMs(attempt))
        attempt += 1
    }

    private fun showNotice() {
        val notice = findViewById<View>(R.id.notice)
        val primary = findViewById<Button>(R.id.primary)
        val secondary = findViewById<Button>(R.id.secondary)
        val (heading, text) = when {
            isLocked -> R.string.locked_title to null
            shown == Shown.OFFLINE -> R.string.offline_title to R.string.offline_text
            shown == Shown.DISCONNECTED -> R.string.gone_title to R.string.gone_text
            else -> null to null
        }
        val hasNotice = isLocked || shown != Shown.CHAT
        notice.visibility = if (hasNotice) View.VISIBLE else View.GONE
        // Out of reach of the keyboard and of screen readers too.
        findViewById<View>(R.id.page).visibility = if (hasNotice) View.INVISIBLE else View.VISIBLE
        findViewById<View>(R.id.progress).visibility = if (isLocked || shown == Shown.DISCONNECTED) View.GONE else View.VISIBLE
        findViewById<TextView>(R.id.title).text = heading?.let(::getString)
        findViewById<TextView>(R.id.text).text = text?.let(::getString)
        primary.visibility = if (heading == null) View.GONE else View.VISIBLE
        secondary.visibility = if (heading == null || isLocked) View.GONE else View.VISIBLE
        if (hasNotice) hideKeyboard()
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
                secondary.setText(R.string.settings_title)
                secondary.setOnClickListener { openSettings() }
            }
        }
    }

    companion object {
        /** The preferences that hold the session last on screen: a new pairing clears them. */
        const val LAST_SESSION = "chat"
        private const val TEXT_STATE = "text"
        private const val PHOTO_STATE = "photo"
        private const val PULSE_MS = 30_000L
    }
}

/** A name a file can be saved under. */
fun downloadName(name: String, isVideo: Boolean): String {
    val clean = baseName(name).replace(Regex("""[\\/:*?"<>|\x00-\x1f]"""), "_").trim().trimStart('.').take(120)
    val base = clean.ifEmpty { "file" }
    return if ('.' in base) base else base + if (isVideo) ".mp4" else ".jpg"
}
