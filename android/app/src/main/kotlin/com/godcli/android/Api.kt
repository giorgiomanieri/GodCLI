package com.godcli.android

import java.io.File
import java.io.IOException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit
import okhttp3.Cache
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

/** The computer answered, but not with what was asked for. An empty 404 means it does not know this phone. */
class ApiException(val status: Int, message: String) : IOException(message)

/** Writes a query value. */
fun encode(value: String): String = URLEncoder.encode(value, "UTF-8").replace("+", "%20")

/**
 * GodCLI's API on the paired computer. Every call blocks: not for the main
 * thread. The phone's key goes, as a cookie, to that computer alone.
 */
class Api(val origin: String, private val key: String, cacheFolder: File? = null) {
    private val host = origin.toHttpUrlOrNull()

    val cookie get() = "${PcClient.COOKIE_NAME}=$key"

    val client: OkHttpClient = OkHttpClient.Builder()
        .connectTimeout(10, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(60, TimeUnit.SECONDS)
        // A redirect can only come from something between here and the computer.
        .followRedirects(false)
        .followSslRedirects(false)
        .apply { if (cacheFolder != null) cache(Cache(File(cacheFolder, "http"), 60L shl 20)) }
        .addNetworkInterceptor { chain ->
            val request = chain.request()
            chain.proceed(if (isPaired(request.url.toString())) request.newBuilder().header("Cookie", cookie).build() else request)
        }
        .build()

    /** Whether an address is on the paired computer. */
    fun isPaired(url: String): Boolean {
        val other = url.toHttpUrlOrNull() ?: return false
        return host != null && other.scheme == host.scheme && other.host == host.host && other.port == host.port
    }

    /** The full address of a path of the API ("/api/…"); a full address stays as it is. */
    fun url(path: String) = if (path.startsWith("/")) origin + path else path

    fun projects(): List<Project> = getArray("/api/projects").map(Json::project)

    fun sessions(project: String): List<Session> = getArray("/api/projects/sessions?path=${encode(project)}").map(Json::session)

    fun session(ref: Ref): Session = Json.session(getObject("/api/sessions/${ref.provider}/${encode(ref.id)}"))

    fun sidebar(): SidebarData = Json.sidebar(getObject("/api/sidebar"))

    fun live(): List<LiveSession> = Json.live(getObject("/api/sidebar/live"))

    fun messages(ref: Ref, limit: Int, offset: Int): Page =
        Json.page(getObject("/api/sessions/${ref.provider}/${encode(ref.id)}/messages?limit=$limit&offset=$offset"))

    fun permissions(ref: Ref): List<PermissionRequest> =
        getArray("/api/chat/permissions?provider=${ref.provider}&sessionId=${encode(ref.id)}").map(Json::permission)

    fun answered(ref: Ref): List<Answered> = getArray("/api/sessions/${ref.provider}/${encode(ref.id)}/questions").map(Json::answered)

    /** An empty id starts a new session in the folder. */
    fun send(ref: Ref, cwd: String, text: String, attachments: List<String>): SendResult {
        val answer = postObject("/api/chat/send", sendBody(ref, cwd, text, attachments))
        return SendResult(answer.text("provider"), answer.text("sessionId"))
    }

    fun interrupt(ref: Ref) {
        postObject("/api/chat/interrupt", JSONObject().put("provider", ref.provider).put("sessionId", ref.id))
    }

    fun answerPermission(id: String, body: JSONObject) {
        postObject("/api/chat/permissions/${encode(id)}", body)
    }

    fun answerQuestion(id: String, body: JSONObject) {
        postObject("/api/chat/questions/${encode(id)}", body)
    }

    fun upload(name: String, mediaType: String, content: RequestBody): Asset {
        val body = MultipartBody.Builder().setType(MultipartBody.FORM).addFormDataPart("file", name, content).build()
        return Json.asset(JSONObject(execute(Request.Builder().url(url("/api/assets")).post(body).build())))
    }

    fun upload(name: String, mediaType: String, bytes: ByteArray): Asset = upload(name, mediaType, bytes.toRequestBody(mediaType.toMediaTypeOrNull()))

    fun stat(paths: List<String>): List<FileEntry> = Json.entries(postObject("/api/fs/stat", JSONObject().put("paths", JSONArray(paths))))

    fun usage(provider: String): Usage =
        Json.usage(getObject("/api/usage/$provider?" + if (provider == "claude") "only=limits" else "days=1"))

    /** The bytes of a picture. */
    fun bytes(address: String): ByteArray = client.newCall(Request.Builder().url(url(address)).build()).execute().use { response ->
        if (!response.isSuccessful) throw ApiException(response.code, "HTTP ${response.code}")
        response.body!!.bytes()
    }

    /** Writes a file of the computer to this phone. */
    fun download(address: String, target: File) {
        client.newCall(Request.Builder().url(url(address)).build()).execute().use { response ->
            if (!response.isSuccessful) throw ApiException(response.code, "HTTP ${response.code}")
            target.outputStream().use { response.body!!.byteStream().copyTo(it) }
        }
    }

    private fun execute(request: Request): String = client.newCall(request).execute().use { response ->
        val body = response.body?.string().orEmpty()
        if (!response.isSuccessful) {
            val message = try {
                JSONObject(body).text("error")
            } catch (_: JSONException) {
                ""
            }
            throw ApiException(response.code, message)
        }
        body
    }

    private fun get(path: String) = execute(Request.Builder().url(url(path)).header("Cache-Control", "no-cache").build())

    private fun getObject(path: String): JSONObject = parse { JSONObject(get(path)) }

    /** An empty list is sometimes written "null". */
    private fun getArray(path: String): JSONArray? = parse { get(path).trim().let { if (it == "null") null else JSONArray(it) } }

    private fun postObject(path: String, body: JSONObject): JSONObject = parse {
        // Bytes, so no charset is added to the type the server checks.
        val content = body.toString().toByteArray().toRequestBody("application/json".toMediaTypeOrNull())
        JSONObject(execute(Request.Builder().url(url(path)).post(content).build()))
    }

    /** Something between the phone and the computer can answer with a page of its own. */
    private fun <T> parse(read: () -> T): T = try {
        read()
    } catch (e: JSONException) {
        throw IOException(e)
    }

    companion object {
        /** The server refuses unknown fields: only what it reads goes. */
        fun sendBody(ref: Ref, cwd: String, text: String, attachments: List<String>): JSONObject {
            val body = JSONObject().put("provider", ref.provider).put("cwd", cwd).put("text", text)
            if (ref.id.isNotEmpty()) body.put("sessionId", ref.id)
            if (attachments.isNotEmpty()) body.put("images", JSONArray(attachments))
            return body
        }

        fun permissionBody(allow: Boolean, updatedInput: JSONObject? = null, message: String = ""): JSONObject {
            val body = JSONObject().put("allow", allow)
            if (updatedInput != null) body.put("updatedInput", updatedInput)
            if (message.isNotEmpty()) body.put("message", message)
            return body
        }
    }
}
