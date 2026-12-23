package com.godcli.android

/*
 * The sidebar's arrangement, without Android: sessions by project, nested ones
 * under their parent (web/src/sidebarState.ts), and what each light says.
 */

/** Violet: working; orange: waiting for you; green: ready; grey: closed or new. */
enum class Light { WORKING, WAITING, READY, OFF }

fun lightOf(ref: Ref, live: Map<String, String>, attention: Set<String>): Light = when {
    ref.id.isEmpty() -> Light.OFF
    live[ref.key] == "waiting" || ref.key in attention -> Light.WAITING
    live[ref.key] == "working" -> Light.WORKING
    ref.key in live -> Light.READY
    else -> Light.OFF
}

/** A closed group takes the light of what is under it: orange before violet. */
fun groupLight(own: Light, under: Collection<Light>): Light = when {
    own == Light.WAITING || Light.WAITING in under -> Light.WAITING
    own == Light.WORKING || Light.WORKING in under -> Light.WORKING
    else -> own
}

data class TreeRow(val session: Session, val depth: Int, val children: Int, val isOpen: Boolean, val light: Light)

/** Favourites first (in the order the server gave), the others newest first. */
fun sortSessions(list: List<Session>): List<Session> =
    list.sortedWith(compareByDescending<Session> { it.pinned }.thenByDescending { if (it.pinned) 0L else millis(it.lastActivity) })

/**
 * The sessions of a project as a tree: a nested session follows its parent, one
 * level in; one whose parent is not in the list stays at the top.
 */
fun buildTree(list: List<Session>, nests: List<Nest>, collapsed: Set<String>, live: Map<String, String>, attention: Set<String>): List<TreeRow> {
    val parents = nests.associate { it.child.key to it.parent.key }
    val byKey = list.associateBy { it.ref.key }
    val children = LinkedHashMap<String, MutableList<Session>>()
    val roots = mutableListOf<Session>()
    for (s in list) {
        val parent = parents[s.ref.key]
        if (parent != null && parent in byKey && parent != s.ref.key) children.getOrPut(parent) { mutableListOf() }.add(s)
        else roots.add(s)
    }
    fun under(key: String, seen: MutableSet<String>): List<Light> = children[key].orEmpty().filter { seen.add(it.ref.key) }
        .flatMap { listOf(lightOf(it.ref, live, attention)) + under(it.ref.key, seen) }
    val out = mutableListOf<TreeRow>()
    val seen = HashSet<String>()
    fun walk(s: Session, depth: Int) {
        val key = s.ref.key
        if (!seen.add(key)) return
        val below = children[key].orEmpty()
        val isOpen = key !in collapsed
        val own = lightOf(s.ref, live, attention)
        out.add(TreeRow(s, depth, below.size, isOpen, if (isOpen || below.isEmpty()) own else groupLight(own, under(key, hashSetOf(key)))))
        if (isOpen) below.forEach { walk(it, depth + 1) } else markSeen(key, children, seen)
    }
    roots.forEach { walk(it, 0) }
    // Sessions only reachable through a cycle: shown at the top so none is lost.
    list.forEach { walk(it, 0) }
    return out
}

private fun markSeen(key: String, children: Map<String, List<Session>>, seen: MutableSet<String>) {
    for (child in children[key].orEmpty()) if (seen.add(child.ref.key)) markSeen(child.ref.key, children, seen)
}

data class ProjectGroup(val project: Project, val sessions: List<Session>)

/**
 * The projects that show, favourites first, then the newest, each with its
 * sessions and those of its worktrees. Archived and trashed ones are left out.
 */
fun groupProjects(projects: List<Project>, sessions: Map<String, List<Session>>, worktrees: Map<String, String>): List<ProjectGroup> {
    val listed = projects.filter { !it.archived && !it.trashed }
    val paths = listed.mapTo(HashSet()) { it.path }
    return listed.filter { worktrees[it.path] !in paths }
        .sortedWith(compareByDescending<Project> { it.pinned }.thenByDescending { if (it.pinned) 0L else millis(it.lastActivity) })
        .map { project ->
            val folders = listOf(project.path) + worktrees.filterValues { it == project.path }.keys
            val own = folders.flatMap { sessions[it].orEmpty() }.filter { !it.archived && !it.trashed }.distinctBy { it.ref.key }
            ProjectGroup(project, sortSessions(own))
        }
}
