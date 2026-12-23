package com.godcli.android

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelsTest {
    @Test fun `a page of messages is read with its pictures and files`() {
        val page = Json.page(
            JSONObject(
                """{"messages":[
                  {"id":"a","sessionId":"s","timestamp":"2026-12-23T10:00:00Z","provider":"claude","kind":"text","role":"user","content":"ciao",
                   "images":[{"mediaType":"image/png","data":"","path":"C:\\x\\a.png","omitted":true,"bytes":3}],"files":[{"path":"C:/f.txt","name":null}]},
                  {"id":"b","timestamp":"","provider":"claude","kind":"text","role":"user","content":"/clear","commandName":"/clear"},
                  {"id":"c","provider":"claude","kind":"tool_use","content":""}
                ],"total":3,"hasMore":true,"offset":0,"limit":50}""",
            ),
        )
        assertEquals(3, page.total)
        assertTrue(page.hasMore)
        assertEquals("C:\\x\\a.png", page.messages[0].images.single().path)
        assertEquals("", page.messages[0].files.single().name)
        assertEquals(listOf("a"), page.messages.filter(::isShown).map { it.id })
    }

    @Test fun `the events the app follows are read`() {
        assertEquals(
            ServerEvent.Activity(Ref("claude", "s"), "working", "", false),
            Json.event("""{"type":"activity","provider":"claude","sessionId":"s","state":"working","tool":"Bash"}"""),
        )
        assertEquals(
            ServerEvent.SessionStarted(Ref("codex", "n"), "o"),
            Json.event("""{"type":"session_started","provider":"codex","sessionId":"n","terminalId":"t","previousSessionId":"o"}"""),
        )
        assertEquals(ServerEvent.PermissionResolved("p"), Json.event("""{"type":"permission_resolved","id":"p","provider":"claude","sessionId":"s"}"""))
        val permission = Json.event(
            """{"type":"permission","request":{"id":"p","provider":"claude","sessionId":"s","toolName":"Bash","input":{"command":"ls"},"createdAt":""}}""",
        ) as ServerEvent.Permission
        assertEquals("ls", inputSummary(permission.request.input))
        assertEquals(ServerEvent.CatalogChanged, Json.event("""{"type":"catalog_changed"}"""))
        assertNull(Json.event("""{"type":"effort"}"""))
        assertNull(Json.event("not json"))
    }

    @Test fun `a question of the terminal is read with its choices`() {
        val event = Json.event(
            """{"type":"attention","provider":"claude","sessionId":"s","cwd":"C:/p","terminalId":"t","reason":"prompt",
              "question":{"id":"q","kind":"prompt","folder":"","prompt":{"approval":true,"title":"Run?","lines":["a"],
              "options":[{"label":"Yes","description":""},{"label":"No"}],"selected":1,"input":false,"links":[]}}}""",
        ) as ServerEvent.Attention
        val prompt = event.question!!.prompt!!
        assertEquals(listOf("Yes", "No"), prompt.options.map { it.label })
        assertEquals(1, prompt.selected)
        assertTrue(prompt.approval)
    }

    @Test fun `the sidebar's nesting and worktrees are read`() {
        val data = Json.sidebar(
            JSONObject("""{"nests":[{"provider":"claude","sessionId":"c","parent":{"provider":"codex","sessionId":"p"}}],"worktrees":{"C:/w":"C:/m"},"colors":{},"favourites":[]}"""),
        )
        assertEquals(Nest(Ref("claude", "c"), Ref("codex", "p")), data.nests.single())
        assertEquals("C:/m", data.worktrees["C:/w"])
        assertTrue(Json.sidebar(JSONObject("""{"nests":null,"worktrees":null}""")).nests.isEmpty())
    }

    @Test fun `only the files that exist are kept`() {
        val entries = Json.entries(JSONObject("""{"entries":[{"path":"a","kind":"file","size":2,"mtime":5},{"path":"b","kind":"missing"}]}"""))
        assertEquals(listOf(FileEntry("a", 2, 5)), entries)
    }

    @Test fun `the plan limits are read`() {
        val usage = Json.usage(
            JSONObject(
                """{"provider":"claude","signedIn":true,"limits":{"status":"ok","plan":"max","stale":false,"windows":[
                  {"id":"session","kind":"session","usedPercent":34.4,"windowMinutes":300,"resetsAt":"2026-12-23T18:00:00Z"}]}}""",
            ),
        )
        assertEquals("ok", usage.status)
        assertEquals(34.4, usage.windows.single().usedPercent, 0.001)
    }

    @Test fun `an answered question keeps its answers by their question`() {
        val answered = Json.answered(JSONObject("""{"id":"q","questions":[{"question":"A?","options":[]}],"answers":{"A?":"yes"},"askedAt":""}"""))
        assertEquals("yes", answered.answers["A?"])
        assertEquals(1, Json.questions(JSONArray("""[{"question":"A?","multiSelect":true}]""")).size)
    }

    @Test fun `a message is sent without what is empty`() {
        val created = Api.sendBody(Ref("claude", ""), "C:/p", "hi", emptyList())
        assertTrue(!created.has("sessionId") && !created.has("images"))
        assertEquals("C:/p", created.getString("cwd"))
        val existing = Api.sendBody(Ref("codex", "s"), "C:/p", "hi", listOf("C:/a.png"))
        assertEquals("s", existing.getString("sessionId"))
        assertEquals("C:/a.png", existing.getJSONArray("images").getString(0))
    }

    @Test fun `a refusal says why`() {
        val body = Api.permissionBody(false, message = "no")
        assertEquals(false, body.getBoolean("allow"))
        assertEquals("no", body.getString("message"))
    }

    @Test fun `the events are asked for with the phone's key`() {
        val request = eventsRequest(Api("https://pc.example.com", "k"))
        assertEquals("godcli_phone=k", request.header("Cookie"))
        assertEquals("https://pc.example.com/api/events", request.url.toString())
        val watch = JSONObject(watchMessage(Ref("claude", "s")))
        assertEquals(listOf("watch", "claude", "s"), listOf(watch.getString("type"), watch.getString("provider"), watch.getString("sessionId")))
        assertEquals("""{"type":"watch"}""", watchMessage(null))
    }

    @Test fun `the phone's key goes to the paired computer alone`() {
        val api = Api("https://pc.example.com", "k")
        assertTrue(api.isPaired("https://pc.example.com/api/assets/x"))
        assertTrue(!api.isPaired("http://pc.example.com/x") && !api.isPaired("https://pc.example.com.evil.test/x"))
        assertEquals("https://pc.example.com/api/x", api.url("/api/x"))
    }
}
