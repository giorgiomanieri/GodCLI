package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Test

private fun session(id: String, last: String = "2026-12-23T10:00:00Z", pinned: Boolean = false, archived: Boolean = false, cwd: String = "C:/p") =
    Session("claude", id, id, "", cwd, last, pinned, archived, false)

private fun nest(child: String, parent: String) = Nest(Ref("claude", child), Ref("claude", parent))

class SessionTreeTest {
    private val list = listOf(session("p"), session("c"), session("g"), session("o"))
    private val nests = listOf(nest("c", "p"), nest("g", "c"))

    @Test fun `nested sessions follow their parent`() {
        val rows = buildTree(list, nests, emptySet(), emptyMap(), emptySet())
        assertEquals(listOf("p" to 0, "c" to 1, "g" to 2, "o" to 0), rows.map { it.session.id to it.depth })
        assertEquals(1, rows[0].children)
    }

    @Test fun `a closed group takes the light of what is under it, orange before violet`() {
        val live = mapOf("claude:p" to "idle", "claude:c" to "working", "claude:g" to "waiting")
        val closed = buildTree(list, nests, setOf("claude:p"), live, emptySet())
        assertEquals(listOf("p", "o"), closed.map { it.session.id })
        assertEquals(Light.WAITING, closed[0].light)
        assertEquals(Light.READY, buildTree(list, nests, emptySet(), live, emptySet())[0].light)
        assertEquals(Light.OFF, closed[1].light)
    }

    @Test fun `sessions nested in a circle still show`() {
        val rows = buildTree(listOf(session("a"), session("b")), listOf(nest("a", "b"), nest("b", "a")), emptySet(), emptyMap(), emptySet())
        assertEquals(setOf("a", "b"), rows.map { it.session.id }.toSet())
    }

    @Test fun `the lights say working, waiting, ready or closed`() {
        val ref = Ref("claude", "s")
        assertEquals(Light.WORKING, lightOf(ref, mapOf(ref.key to "working"), emptySet()))
        assertEquals(Light.WAITING, lightOf(ref, mapOf(ref.key to "working"), setOf(ref.key)))
        assertEquals(Light.READY, lightOf(ref, mapOf(ref.key to "idle"), emptySet()))
        assertEquals(Light.OFF, lightOf(ref, emptyMap(), emptySet()))
        assertEquals(Light.OFF, lightOf(Ref("claude", ""), emptyMap(), emptySet()))
    }

    @Test fun `archived projects and sessions are hidden, worktrees join their project`() {
        fun project(path: String, last: String, archived: Boolean = false) = Project(path, "", "", last, false, archived, false)
        val groups = groupProjects(
            listOf(project("C:/old", "2026-01-01T00:00:00Z"), project("C:/p", "2026-12-01T00:00:00Z"), project("C:/w", "2026-12-02T00:00:00Z"), project("C:/a", "", true)),
            mapOf(
                "C:/p" to listOf(session("1", "2026-12-01T00:00:00Z"), session("x", archived = true)),
                "C:/w" to listOf(session("2", "2026-12-02T00:00:00Z", cwd = "C:/w")),
            ),
            mapOf("C:/w" to "C:/p"),
        )
        assertEquals(listOf("C:/p", "C:/old"), groups.map { it.project.path })
        assertEquals(listOf("2", "1"), groups[0].sessions.map { it.id })
    }
}
