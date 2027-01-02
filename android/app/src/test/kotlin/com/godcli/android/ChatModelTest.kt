package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private fun message(id: String, role: String = "assistant", content: String = id, time: String = "", provider: String = "claude") =
    Message(id = id, timestamp = time, provider = provider, kind = "text", role = role, content = content)

class ChatModelTest {
    @Test fun `a message read again takes its own place, a new one goes at the end`() {
        val current = listOf(message("a"), message("b"))
        val merged = mergeMessages(current, listOf(message("b", content = "new"), message("c")))
        assertEquals(listOf("a", "new", "c"), merged.map { it.content })
        assertTrue(mergeMessages(current, listOf(message("a"))) === current)
        assertEquals(listOf("z", "a", "b"), mergeMessages(current, listOf(message("z")), prepend = true).map { it.id })
    }

    @Test fun `older messages are twenty written ones, whatever the steps between them`() {
        // 30 written messages, each followed by 99 steps: more rows than a page holds.
        val all = (0 until 3000).map { if (it % 100 == 0) message("t$it") else message("s$it").copy(kind = "tool_use") }
        val read = { limit: Int, offset: Int ->
            val end = (all.size - offset).coerceAtLeast(0)
            val start = (end - limit).coerceAtLeast(0)
            Page(all.subList(start, end), all.size, start > 0)
        }
        val first = readOlder(0, read)
        assertEquals(20, first.messages.count(::isShown))
        assertEquals("t1000", first.messages.first().id)
        assertTrue(first.hasMore)
        val second = readOlder(first.messages.size, read)
        assertEquals(10, second.messages.count(::isShown))
        assertEquals(all, second.messages + first.messages)
        assertTrue(!second.hasMore)
    }

    @Test fun `a message the events missed goes where it was written`() {
        val merged = mergeInPlace(listOf(message("a"), message("c")), listOf(message("a"), message("b"), message("c"), message("d")))
        assertEquals(listOf("a", "b", "c", "d"), merged.map { it.id })
    }

    @Test fun `answered questions sit where they were asked, messages on their way at the end`() {
        val messages = listOf(message("a", time = "2026-12-23T10:00:00Z"), message("b", time = "2026-12-23T10:10:00Z"))
        val answered = Answered("q", emptyList(), emptyMap(), "2026-12-23T10:05:00Z")
        val items = chatItems(messages, listOf(answered), listOf(message("local:1", "user")), "C:/p")
        assertEquals(listOf("a", "q:q", "b", "local:1"), items.map { it.key })
        assertTrue((items.last() as ChatItem.Text).isPending)
    }

    @Test fun `an answer's attachment block becomes cards, never text`() {
        val attached = attachedFiles("Ecco\n```allegati\nout.png\n- \"C:\\other\\a b.pdf\"\n```\nfine", "C:\\p")
        assertEquals("Ecco\n\nfine", attached.text)
        assertEquals(listOf("C:\\p\\out.png", "C:\\other\\a b.pdf"), attached.paths)
        // Still streaming.
        assertEquals("Ecco", attachedFiles("Ecco\n```allegati\nout.png", "C:/p").text)
    }

    @Test fun `a handoff is not shown, and the message sent comes back with it`() {
        val sent = "Passaggio di consegne da Codex\n\ncose\n\n---\n\nvai avanti"
        assertEquals("vai avanti", withoutHandoff(sent))
        assertTrue(isEchoed("vai avanti", message("a", "user", sent)))
        assertTrue(!isEchoed("vai", message("a", "user", sent)))
    }

    @Test fun `other agents' media are looked for where they are named`() {
        val paths = mentionedMedia("In `out/` c'è `plot.png`.", "C:/p")
        assertEquals(listOf("C:/p/out/plot.png", "C:/p/plot.png"), paths)
    }

    @Test fun `a file is read from the uploads, the session's folder or as media`() {
        assertEquals("/api/assets/1700000000000-0123456789abcdef.png", fileAddress("C:/assets/1700000000000-0123456789abcdef.png", "C:/p"))
        assertEquals("/api/workspace/raw?root=C%3A%2Fp&path=a%2Fb.txt&v=7", fileAddress("C:\\p\\a\\b.txt", "C:/p", 7))
        assertEquals("/api/fs/media?path=C%3A%2Fz%2Fv.mp4&v=0", fileAddress("C:/z/v.mp4", "C:/p"))
        assertNull(fileAddress("C:/z/secret.txt", "C:/p"))
        assertNull(insideFolder("C:/p/../x", "C:/p"))
    }

    @Test fun `one question at a time, and every one answered before sending`() {
        val draft = QuestionDraft(
            listOf(
                Question("A?", "", listOf(Option("x", ""), Option("y", "")), false),
                Question("B?", "", listOf(Option("u", ""), Option("v", "")), true),
            ),
        )
        draft.toggle(0, "x")
        draft.toggle(0, "y")
        assertEquals("y", draft.answer(0))
        draft.write(0, "mine")
        assertEquals("mine", draft.answer(0))
        assertTrue(!draft.isReady && !draft.isLast)
        draft.index = 1
        draft.toggle(1, "v")
        draft.toggle(1, "u")
        draft.write(1, "w")
        assertTrue(draft.isReady && draft.isLast)
        assertEquals(mapOf("A?" to "mine", "B?" to "u, v, w"), draft.answers())
    }

    @Test fun `a question shows only the pictures it names, once`() {
        val questions = listOf(
            Question("Quale tra `shots/a b.png` e shots/c.jpg?", "", emptyList(), false),
            Question("Ancora le stesse?", "", listOf(Option("`shots/a b.png`", "shots/c.jpg")), false),
            Question("Vedi https://example.com/x.png", "", emptyList(), false),
        )
        assertEquals(listOf("shots/a b.png", "shots/c.jpg"), questionImagesAt(questions, 0))
        assertTrue(questionImagesAt(questions, 1).isEmpty())
        assertTrue(questionImagesAt(questions, 2).isEmpty())
        assertEquals("Quale tra a b.png e c.jpg?", questionDisplayText(questions[0].question))
    }
}
