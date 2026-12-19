package com.godcli.android

import com.sun.net.httpserver.HttpServer
import java.net.InetSocketAddress
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import org.json.JSONObject

class PcClientTest {
    private class Answer(val status: Int, val body: String, val location: String? = null)

    private lateinit var server: HttpServer
    private var answer = Answer(200, "")
    private var lastRequest = ""
    private val client get() = PcClient("http://127.0.0.1:${server.address.port}", "secret")

    @Before fun start() {
        server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        server.createContext("/") { exchange ->
            lastRequest = listOf(exchange.requestMethod, exchange.requestURI, exchange.requestHeaders.getFirst("Cookie"), exchange.requestBody.reader().readText()).joinToString(" ")
            answer.location?.let { exchange.responseHeaders.add("Location", it) }
            val bytes = answer.body.toByteArray()
            exchange.sendResponseHeaders(answer.status, if (bytes.isEmpty()) -1 else bytes.size.toLong())
            exchange.responseBody.use { if (bytes.isNotEmpty()) it.write(bytes) }
        }
        server.start()
    }

    @After fun stop() = server.stop(0)

    @Test fun `only GodCLI's own answer is reachable`() {
        answer = Answer(200, """{"success":true,"data":{"vapidPublicKey":"BKey"}}""")
        assertEquals(PcState.Reachable("BKey"), client.check())
        assertEquals("GET /api/phones/self godcli_phone=secret ", lastRequest)
        // The sign-in page of a hotel network.
        answer = Answer(200, "<html>Welcome</html>")
        assertEquals(PcState.Unreachable, client.check())
        answer = Answer(302, "", "https://hotel.example/login")
        assertEquals(PcState.Unreachable, client.check())
    }

    @Test fun `only an empty 404 means disconnected`() {
        answer = Answer(404, "")
        assertEquals(PcState.Disconnected, client.check())
        answer = Answer(404, "<html>Not found</html>")
        assertEquals(PcState.Unreachable, client.check())
    }

    @Test fun `a computer that is off never looks disconnected`() {
        for (status in listOf(401, 403, 500, 502, 530)) {
            answer = Answer(status, "")
            assertEquals(PcState.Unreachable, client.check())
        }
        val stopped = client
        server.stop(0)
        assertEquals(PcState.Unreachable, stopped.check())
    }

    @Test fun `a code becomes a key, or says why not`() {
        answer = Answer(200, """{"success":true,"data":{"key":"the-key","phoneId":"p1"}}""")
        assertEquals(ClaimResult.Paired("the-key"), client.claim("code", "Pixel \"9\""))
        assertEquals("""{"code":"code","name":"Pixel \"9\""}""", lastRequest.substringAfter("secret "))
        answer = Answer(403, """{"error":{"code":"PHONE_CODE_INVALID"}}""")
        assertEquals(ClaimResult.CodeRefused, client.claim("code", "x"))
        answer = Answer(429, """{"error":{"code":"PHONE_TOO_MANY_ATTEMPTS"}}""")
        assertEquals(ClaimResult.CodeRefused, client.claim("code", "x"))
        // Cloudflare's own refusal says nothing about the code.
        answer = Answer(403, "<html>Blocked</html>")
        assertEquals(ClaimResult.Unreachable, client.claim("code", "x"))
        answer = Answer(530, "error code: 1033")
        assertEquals(ClaimResult.Unreachable, client.claim("code", "x"))
        answer = Answer(200, "{}")
        assertEquals(ClaimResult.Unreachable, client.claim("code", "x"))
    }

    @Test fun `it tells the computer where to send the notifications`() {
        answer = Answer(200, """{"success":true}""")
        assertEquals(true, client.registerPush("https://push.example/1", "pub", "auth"))
        assertEquals("PUT /api/phones/push godcli_phone=secret ", lastRequest.substringBefore("{"))
        val sent = JSONObject(lastRequest.substringAfter("secret "))
        assertEquals("https://push.example/1", sent.getString("endpoint"))
        assertEquals("pub", sent.getJSONObject("keys").getString("p256dh"))
        assertEquals("auth", sent.getJSONObject("keys").getString("auth"))
        answer = Answer(530, "")
        assertEquals(false, client.registerPush("https://push.example/1", "pub", "auth"))
    }

    @Test fun `it waits longer between attempts, up to 15 seconds`() {
        assertEquals(listOf(2, 4, 8, 15, 15), (0..4).map { (retryDelayMs(it) / 1000).toInt() })
    }
}
