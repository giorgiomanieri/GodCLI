package com.godcli.android

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Canvas
import android.graphics.Paint
import android.os.Handler
import android.os.Looper
import android.text.Editable
import android.text.TextUtils
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.RecyclerView
import java.io.IOException
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import java.util.concurrent.Executor
import java.util.concurrent.Executors

/** One line of the list: a project's name or one of its sessions. */
private sealed interface Line {
    data class Heading(val path: String, val name: String, val isOpen: Boolean, val count: Int, val light: Light) : Line

    data class Entry(val row: TreeRow) : Line
}

/**
 * The bar of the sessions: by project, nested ones under their parent with an
 * arrow, a line and a count; search, a new session, and at the bottom the
 * usage and the settings. Used from the main thread.
 */
class SidebarController(private val host: Host, private val state: LiveState) {
    interface Host {
        val context: Context
        val api: Api
        val worker: Executor
        val current: Ref?

        fun openSession(session: Session)

        fun newSession(projects: List<Project>)

        fun openUsage()

        fun openSettings()

        fun apiFailed(error: IOException)

        /** The lists were read again: a title or a state may have changed. */
        fun listsChanged()
    }

    private val context get() = host.context
    private val main = Handler(Looper.getMainLooper())
    // Its own: many projects must not hold back the chat.
    private val readers = Executors.newFixedThreadPool(4)
    private var projects = emptyList<Project>()
    private val sessions = HashMap<String, List<Session>>()
    private var data = SidebarData()
    private var generation = 0
    private var query = ""
    private var lines = emptyList<Line>()
    private val preferences by lazy { context.getSharedPreferences("sidebar", Context.MODE_PRIVATE) }
    private val collapsed by lazy { HashSet(preferences.getStringSet("collapsed", emptySet()).orEmpty()) }

    private val closedProjects by lazy { HashSet(preferences.getStringSet("closedProjects", emptySet()).orEmpty()) }

    private val search by lazy {
        EditText(context).apply {
            setHint(R.string.search_hint)
            textSize = 15f
            setTextColor(context.getColor(R.color.text))
            setHintTextColor(context.getColor(R.color.text_muted))
            background = context.box(R.color.surface_2, 12f, R.color.border)
            pad(12, 8)
            isSingleLine = true
            visibility = View.GONE
            addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) = Unit
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) = Unit
                override fun afterTextChanged(s: Editable?) {
                    query = s?.toString().orEmpty().trim()
                    render()
                }
            })
        }
    }
    private val empty by lazy {
        context.label(context.getString(R.string.no_sessions), 14f, R.color.text_muted).apply {
            gravity = Gravity.CENTER
            pad(20, 20)
            visibility = View.GONE
        }
    }
    private val usage by lazy { context.label("", 12f, R.color.text_muted) }
    private val adapter = Adapter()

    val view: View by lazy { build() }

    private fun build(): View {
        val title = context.label(context.getString(R.string.sessions), 17f, R.color.text, true)
        val header = context.row(
            title.sized(0, WRAP, 1f),
            context.iconButton(R.drawable.ic_search, R.string.search, R.color.text_2) { toggleSearch() },
            context.iconButton(R.drawable.ic_plus, R.string.new_session, R.color.text_2) { host.newSession(listedProjects()) },
        )
        header.setPadding(context.dp(16), context.dp(8), context.dp(6), context.dp(4))
        val list = RecyclerView(context).apply {
            layoutManager = LinearLayoutManager(context)
            adapter = this@SidebarController.adapter
            itemAnimator = null
            clipToPadding = false
            setPadding(context.dp(8), 0, context.dp(8), context.dp(8))
        }
        val usageButton = context.row(
            android.widget.ImageView(context).apply {
                setImageResource(R.drawable.ic_chart)
                imageTintList = ColorStateList.valueOf(context.getColor(R.color.text_2))
                layoutParams = params(context.dp(20), context.dp(20))
            },
            context.label(context.getString(R.string.usage), 15f).margins(left = 10),
            usage.margins(left = 10),
        )
        usageButton.background = context.pressable(null)
        usageButton.pad(6, 10)
        usageButton.isClickable = true
        usageButton.isFocusable = true
        usageButton.setOnClickListener { host.openUsage() }
        val footer = context.row(
            usageButton.sized(WRAP),
            View(context).sized(0, 1, 1f),
            context.iconButton(R.drawable.ic_gear, R.string.settings_title, R.color.text_2) { host.openSettings() },
        )
        footer.pad(10, 6)
        val divider = View(context).apply { setBackgroundColor(context.getColor(R.color.border)) }
        val frame = FrameLayout(context).apply {
            addView(list, FrameLayout.LayoutParams(MATCH, MATCH))
            addView(empty, FrameLayout.LayoutParams(MATCH, WRAP))
        }
        return context.column(
            header,
            search.margins(12, 4, 12, 4),
            frame.sized(MATCH, 0, 1f),
            divider.sized(MATCH, context.dp(1)),
            footer,
        ).apply { setBackgroundColor(context.getColor(R.color.surface)) }
    }

    private fun toggleSearch() {
        val keyboard = context.getSystemService(InputMethodManager::class.java)
        if (search.visibility == View.VISIBLE) {
            closeSearch()
        } else {
            search.visibility = View.VISIBLE
            search.requestFocus()
            keyboard.showSoftInput(search, 0)
        }
    }

    /** True when there was a search to close: the back key stops there. */
    fun closeSearch(): Boolean {
        if (search.visibility != View.VISIBLE) return false
        search.text.clear()
        search.visibility = View.GONE
        context.getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(search.windowToken, 0)
        return true
    }

    private fun listedProjects() = groupProjects(projects, emptyMap(), data.worktrees).map { it.project }

    fun find(ref: Ref): Session? = sessions.values.asSequence().flatten().firstOrNull { it.ref == ref }

    /** Reads projects, sessions, nesting and states again. */
    fun reload() {
        val started = ++generation
        val api = host.api
        run(started, { api.live() }) {
            state.load(it)
            render()
            host.listsChanged()
        }
        run(started, { api.sidebar() }) {
            data = it
            render()
        }
        run(started, { api.projects() }) { list ->
            projects = list
            sessions.keys.retainAll(list.mapTo(HashSet()) { it.path })
            render()
            list.filter { !it.archived && !it.trashed }.sortedByDescending { millis(it.lastActivity) }.forEach { project ->
                run(started, { api.sessions(project.path) }) {
                    sessions[project.path] = it
                    render()
                    host.listsChanged()
                }
            }
        }
        readUsage()
    }

    private val reloadSoon = Runnable { reload() }

    /** Once for many events close together. */
    fun reloadLater(delayMs: Long = 600) {
        main.removeCallbacks(reloadSoon)
        main.postDelayed(reloadSoon, delayMs)
    }

    private fun readUsage() {
        val api = host.api
        readers.execute {
            val session = try {
                api.usage("claude").windows.firstOrNull { it.kind == "session" }
            } catch (_: IOException) {
                null
            }
            main.post { usage.text = session?.let { context.getString(R.string.usage_short, Math.round(it.usedPercent).toInt()) }.orEmpty() }
        }
    }

    private fun <T> run(started: Int, read: () -> T, done: (T) -> Unit) {
        readers.execute {
            try {
                val result = read()
                main.post { if (started == generation) done(result) }
            } catch (e: IOException) {
                main.post { if (started == generation) host.apiFailed(e) }
            }
        }
    }

    /** After [state] has taken the event. */
    fun onEvent(event: ServerEvent) {
        when (event) {
            ServerEvent.CatalogChanged -> reloadLater()
            is ServerEvent.SessionStarted -> {
                render()
                // The server lists a new session's file, and its title, a few seconds later.
                if (find(event.ref)?.title.isNullOrEmpty()) reloadLater(3_000)
            }
            is ServerEvent.Activity -> {
                render()
                if (event.state == "idle" && !event.closed && find(event.ref)?.title.isNullOrEmpty()) reloadLater(2_000)
            }
            is ServerEvent.Attention, is ServerEvent.Messages -> render()
            else -> Unit
        }
    }

    fun render() {
        val needle = query.lowercase(Locale.getDefault())
        val next = mutableListOf<Line>()
        for (group in groupProjects(projects, sessions, data.worktrees)) {
            val name = group.project.label
            var list = group.sessions
            val isSearching = needle.isNotEmpty()
            if (isSearching && needle !in name.lowercase(Locale.getDefault())) list = list.filter { needle in it.label.lowercase(Locale.getDefault()) }
            if (list.isEmpty()) continue
            val path = group.project.path
            // While searching every match shows, also in a closed project.
            val isOpen = isSearching || path !in closedProjects
            val light = if (isOpen) Light.OFF else groupLight(Light.OFF, list.map { lightOf(it.ref, state.live, state.attention.keys) })
            next.add(Line.Heading(path, name, isOpen, list.size, light))
            if (!isOpen) continue
            // While searching every match shows, also one under a closed parent.
            buildTree(list, data.nests, if (isSearching) emptySet() else collapsed, state.live, state.attention.keys).forEach { next.add(Line.Entry(it)) }
        }
        lines = next
        empty.visibility = if (next.isEmpty()) View.VISIBLE else View.GONE
        adapter.notifyDataSetChanged()
    }

    private fun toggle(ref: Ref) {
        if (!collapsed.remove(ref.key)) collapsed.add(ref.key)
        preferences.edit().putStringSet("collapsed", HashSet(collapsed)).apply()
        render()
    }

    private fun toggleProject(path: String) {
        if (!closedProjects.remove(path)) closedProjects.add(path)
        preferences.edit().putStringSet("closedProjects", HashSet(closedProjects)).apply()
        render()
    }

    fun close() {
        main.removeCallbacksAndMessages(null)
        readers.shutdown()
    }

    /** A session's row: indented under its parents, with their vertical lines. */
    private inner class EntryView(context: Context) : LinearLayout(context) {
        private val paint = Paint().apply { color = context.getColor(R.color.border_strong) }
        var depth = 0
        val arrow = TextView(context).apply {
            textSize = 13f
            gravity = Gravity.CENTER
            setTextColor(context.getColor(R.color.text_2))
        }
        val light = LightView(context)
        val title = context.label("", 15f).apply {
            isSingleLine = true
            ellipsize = TextUtils.TruncateAt.END
        }
        val count = context.label("", 12f, R.color.text_2).apply {
            background = context.box(R.color.surface_2, 9f, R.color.border)
            gravity = Gravity.CENTER
            minWidth = context.dp(26)
            pad(6, 1)
        }
        val time = context.label("", 12f, R.color.text_muted)

        init {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setWillNotDraw(false)
            minimumHeight = context.dp(46)
            addView(arrow, params(context.dp(26), context.dp(44)))
            addView(light)
            addView(title, params(0, WRAP, 1f).apply { marginStart = context.dp(8) })
            addView(count, params(WRAP).apply { marginStart = context.dp(8) })
            addView(time, params(WRAP).apply { marginStart = context.dp(8) })
        }

        override fun onDraw(canvas: Canvas) {
            super.onDraw(canvas)
            for (level in 0 until depth) {
                val x = context.dp(13 + level * 28).toFloat()
                canvas.drawRect(x, 0f, x + context.dp(1), height.toFloat(), paint)
            }
        }
    }

    /** A project's name: a tap closes or opens its sessions. Closed, it says how many and whether one needs a look. */
    private inner class HeadingView(context: Context) : LinearLayout(context) {
        val arrow = TextView(context).apply {
            textSize = 13f
            gravity = Gravity.CENTER
            setTextColor(context.getColor(R.color.text_2))
        }
        val name = context.label("", 12f, R.color.text_muted, true).apply {
            isSingleLine = true
            ellipsize = TextUtils.TruncateAt.END
        }
        val light = LightView(context)
        val count = context.label("", 12f, R.color.text_muted)

        init {
            orientation = HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            minimumHeight = context.dp(42)
            setPadding(0, context.dp(6), context.dp(10), 0)
            addView(arrow, params(context.dp(26), context.dp(36)))
            addView(name, params(0, WRAP, 1f))
            addView(light)
            addView(count, params(WRAP).apply { marginStart = context.dp(8) })
            background = context.pressable(null)
            isClickable = true
            isFocusable = true
        }
    }

    private inner class Holder(view: View) : RecyclerView.ViewHolder(view)

    private inner class Adapter : RecyclerView.Adapter<Holder>() {
        override fun getItemCount() = lines.size

        override fun getItemViewType(position: Int) = if (lines[position] is Line.Heading) 0 else 1

        override fun onCreateViewHolder(parent: ViewGroup, viewType: Int): Holder {
            val view = if (viewType == 0) {
                HeadingView(context)
            } else {
                EntryView(context)
            }
            view.layoutParams = RecyclerView.LayoutParams(MATCH, WRAP)
            return Holder(view)
        }

        override fun onBindViewHolder(holder: Holder, position: Int) {
            when (val line = lines[position]) {
                is Line.Heading -> bind(holder.itemView as HeadingView, line)
                is Line.Entry -> bind(holder.itemView as EntryView, line.row)
            }
        }

        private fun bind(view: HeadingView, line: Line.Heading) {
            view.arrow.text = if (line.isOpen) "▾" else "▸"
            view.name.text = line.name
            view.light.light = line.light
            view.light.visibility = if (line.light == Light.OFF) View.GONE else View.VISIBLE
            view.count.text = line.count.toString()
            view.count.visibility = if (line.isOpen) View.GONE else View.VISIBLE
            view.setOnClickListener { toggleProject(line.path) }
        }

        private fun bind(view: EntryView, row: TreeRow) {
            val session = row.session
            view.depth = row.depth
            view.setPadding(context.dp(row.depth * 28), 0, context.dp(10), 0)
            view.invalidate()
            view.background = context.pressable(if (session.ref == host.current) context.box(R.color.surface_3, 10f) else null)
            val hasChildren = row.children > 0
            view.arrow.text = if (!hasChildren) "" else if (row.isOpen) "▾" else "▸"
            view.arrow.isClickable = hasChildren
            view.arrow.contentDescription = if (hasChildren) context.getString(if (row.isOpen) R.string.collapse else R.string.expand) else null
            view.arrow.setOnClickListener(if (hasChildren) View.OnClickListener { toggle(session.ref) } else null)
            view.arrow.isClickable = hasChildren
            view.light.light = row.light
            view.title.text = session.label
            view.count.visibility = if (hasChildren && !row.isOpen) View.VISIBLE else View.GONE
            view.count.text = row.children.toString()
            view.time.text = rowTime(
                session.lastActivity, Instant.now(), ZoneId.systemDefault(), Locale.getDefault(),
                context.getString(R.string.now), context.getString(R.string.yesterday),
            )
            view.setOnClickListener { host.openSession(session) }
        }
    }
}
