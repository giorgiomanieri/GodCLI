package com.godcli.android

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.provider.OpenableColumns
import android.widget.Toast
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.FileProvider
import androidx.fragment.app.FragmentActivity
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okio.BufferedSink
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.Executor

/** As the server's maxAssetBytes and MaxAttachments. */
const val MAX_UPLOAD_BYTES = 500L * 1024 * 1024

/** An image over this is made smaller: the models take no larger one. */
const val MAX_IMAGE_BYTES = 10 * 1024 * 1024
const val MAX_ATTACHMENTS = 10

/** The images the server keeps as images (assets_routes.go). */
private val IMAGE_TYPES = setOf("image/png", "image/jpeg", "image/webp", "image/gif")

/** Whether another app lends this as a picture; a plain path could point into this app's own files. */
fun isSharedPhoto(scheme: String?, type: String?): Boolean = scheme == "content" && type?.startsWith("image/") == true

/** Null past [limit] bytes. */
fun readUpTo(input: InputStream, limit: Int): ByteArray? {
    val out = ByteArrayOutputStream()
    val buffer = ByteArray(64 * 1024)
    while (true) {
        val count = input.read(buffer)
        if (count < 0) return out.toByteArray()
        out.write(buffer, 0, count)
        if (out.size() > limit) return null
    }
}

/**
 * A file picked for the next message: read and uploaded as soon as it is added.
 * [bytes] are kept for pictures, which the editor opens.
 */
class Attachment(val id: Int, var name: String) {
    var type = ""
    var bytes: ByteArray? = null
    var preview: Bitmap? = null
    var size = 0L
    var asset: Asset? = null

    val isImage get() = type in IMAGE_TYPES
    val isVideo get() = type.startsWith("video/")
}

/** The attachments of the message being written, and where they come from. */
class Attachments(
    private val activity: FragmentActivity,
    private val worker: Executor,
    private val api: () -> Api?,
    private val changed: () -> Unit,
) {
    val items = mutableListOf<Attachment>()
    private var nextId = 0
    private var photo: Uri? = null

    private val camera = activity.registerForActivityResult(ActivityResultContracts.TakePicture()) { isTaken ->
        photo?.takeIf { isTaken }?.let { add(it) }
        photo = null
    }
    // The scanner of the pairing code declares the camera: Android then wants its permission for the camera app too.
    private val cameraPermission = activity.registerForActivityResult(ActivityResultContracts.RequestPermission()) { isGranted ->
        if (isGranted) openCamera() else toast(R.string.camera_blocked)
    }
    private val gallery = activity.registerForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(MAX_ATTACHMENTS)) { chosen -> chosen.forEach(::add) }
    private val documents = activity.registerForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { chosen -> chosen.forEach(::add) }

    private fun toast(text: Int) = Toast.makeText(activity, text, Toast.LENGTH_LONG).show()

    private fun toast(text: String) = Toast.makeText(activity, text, Toast.LENGTH_LONG).show()

    /** Where the camera was asked to leave its photo: kept if the screen is drawn again meanwhile. */
    fun state(): String? = photo?.toString()

    fun restore(state: String?) {
        photo = state?.let(Uri::parse)
    }

    val assets get() = items.mapNotNull { it.asset }
    val isUploading get() = items.any { it.asset == null }

    fun takePhoto() {
        if (activity.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) openCamera()
        else cameraPermission.launch(Manifest.permission.CAMERA)
    }

    private fun openCamera() {
        val folder = File(activity.cacheDir, "photos").apply { mkdirs() }
        // A photo is read as soon as it is taken: only today's stay.
        folder.listFiles()?.filter { System.currentTimeMillis() - it.lastModified() > 24 * 3_600_000L }?.forEach { it.delete() }
        val name = SimpleDateFormat("yyyyMMdd-HHmmss", Locale.ROOT).format(Date())
        val target = FileProvider.getUriForFile(activity, "${activity.packageName}.files", File(folder, "photo-$name.jpg"))
        photo = target
        launch { camera.launch(target) }
    }

    fun pickMedia() = launch { gallery.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) }

    fun pickFiles() = launch { documents.launch(arrayOf("*/*")) }

    private fun launch(open: () -> Unit) = try {
        open()
    } catch (_: ActivityNotFoundException) {
        toast(R.string.no_app)
    }

    private fun nameOf(uri: Uri): String = try {
        activity.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { if (it.moveToFirst()) it.getString(0) else null }
    } catch (_: RuntimeException) {
        // The other app's own code answers: whatever goes wrong there, the file still has a name.
        null
    } ?: uri.lastPathSegment ?: "file"

    /** The size the other app gives, or -1. */
    private fun sizeOf(uri: Uri): Long = try {
        activity.contentResolver.query(uri, arrayOf(OpenableColumns.SIZE), null, null, null)?.use { if (it.moveToFirst() && !it.isNull(0)) it.getLong(0) else null }
    } catch (_: RuntimeException) {
        null
    } ?: -1L

    /** A file read while it is sent: a large one never waits in memory. */
    private fun streamed(uri: Uri, type: String) = object : RequestBody() {
        override fun contentType() = type.toMediaTypeOrNull()

        override fun writeTo(sink: BufferedSink) {
            val input = activity.contentResolver.openInputStream(uri) ?: throw IOException("no content")
            input.use { it.copyTo(sink.outputStream()) }
        }
    }

    private fun newItem(name: String): Attachment? {
        if (items.size >= MAX_ATTACHMENTS) {
            toast(R.string.too_many)
            return null
        }
        return Attachment(++nextId, name).also(items::add)
    }

    fun add(uri: Uri) {
        val item = newItem("…") ?: return
        changed()
        val target = api()
        worker.execute {
            var name = "file"
            var problem: String? = null
            try {
                name = nameOf(uri)
                var type = activity.contentResolver.getType(uri) ?: "application/octet-stream"
                var bytes = if (type.startsWith("image/")) activity.contentResolver.openInputStream(uri)?.use { readUpTo(it, 4 * MAX_IMAGE_BYTES) } else null
                // An image over the limit is made smaller on this device, not refused.
                if (bytes != null && bytes.size > MAX_IMAGE_BYTES && type in IMAGE_TYPES) {
                    bytes = shrink(bytes)
                    type = "image/jpeg"
                    name = name.substringBeforeLast('.') + ".jpg"
                }
                val size = bytes?.size?.toLong() ?: sizeOf(uri)
                if (size > MAX_UPLOAD_BYTES) {
                    problem = activity.getString(R.string.too_big, name)
                } else if (bytes != null) {
                    upload(item, target, name, type, bytes, decodePicture(bytes, 300))
                } else {
                    val preview = if (type.startsWith("video/")) frame(uri) else null
                    upload(item, target, name, type, size, streamed(uri, type), null, preview)
                }
            } catch (e: ApiException) {
                // Away from home Cloudflare's tunnel refuses a request over 100 MB before GodCLI sees it.
                problem = activity.getString(if (e.status == 413) R.string.tunnel_limit else R.string.upload_failed, name)
            } catch (_: IOException) {
                problem = activity.getString(R.string.upload_failed, name)
            } catch (_: SecurityException) {
                problem = activity.getString(R.string.upload_failed, name)
            }
            problem?.let { fail(item, it) }
        }
    }

    /** A picture made here (the editor's): it takes the place of [old], or is added. */
    fun addImage(bytes: ByteArray, type: String, old: Attachment? = null) {
        val name = "image-${System.currentTimeMillis()}." + if (type == "image/png") "png" else "jpg"
        val at = old?.let(items::indexOf) ?: -1
        val item = if (at >= 0) Attachment(++nextId, name).also { items[at] = it } else newItem(name) ?: return
        changed()
        val target = api()
        worker.execute {
            try {
                upload(item, target, name, type, bytes, decodePicture(bytes, 300))
            } catch (_: IOException) {
                fail(item, activity.getString(R.string.upload_failed, name))
            }
        }
    }

    private fun upload(item: Attachment, target: Api?, name: String, type: String, bytes: ByteArray, preview: Bitmap?) =
        upload(item, target, name, type, bytes.size.toLong(), bytes.toRequestBody(type.toMediaTypeOrNull()), bytes, preview)

    private fun upload(item: Attachment, target: Api?, name: String, type: String, size: Long, content: RequestBody, bytes: ByteArray?, preview: Bitmap?) {
        activity.runOnUiThread {
            item.name = name
            item.type = type
            item.size = size.coerceAtLeast(0)
            item.preview = preview
            if (type in IMAGE_TYPES) item.bytes = bytes
            changed()
        }
        if (target == null) throw IOException("not paired")
        val asset = target.upload(name, content)
        activity.runOnUiThread {
            item.asset = asset
            changed()
        }
    }

    private fun fail(item: Attachment, message: String) = activity.runOnUiThread {
        if (items.remove(item)) toast(message)
        changed()
    }

    private fun shrink(bytes: ByteArray): ByteArray? {
        val bitmap = decodePicture(bytes, 4096) ?: return null
        val out = ByteArrayOutputStream()
        bitmap.compress(Bitmap.CompressFormat.JPEG, 85, out)
        return out.toByteArray().takeIf { it.size <= MAX_IMAGE_BYTES }
    }

    private fun frame(uri: Uri): Bitmap? {
        val retriever = MediaMetadataRetriever()
        return try {
            retriever.setDataSource(activity, uri)
            retriever.getFrameAtTime(0)?.let { Bitmap.createScaledBitmap(it, 300, (300f * it.height / it.width).toInt().coerceAtLeast(1), true) }
        } catch (_: RuntimeException) {
            null
        } finally {
            retriever.release()
        }
    }

    fun remove(item: Attachment) {
        items.remove(item)
        changed()
    }

    fun clear() {
        items.clear()
        changed()
    }

    /** The photos another app shares with GodCLI. */
    @Suppress("DEPRECATION") // Their replacements need Android 13.
    fun sharedBy(intent: Intent): List<Uri> {
        val uris = when (intent.action) {
            Intent.ACTION_SEND -> listOfNotNull(intent.getParcelableExtra<Uri>(Intent.EXTRA_STREAM))
            Intent.ACTION_SEND_MULTIPLE -> intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM).orEmpty()
            else -> return emptyList()
        }
        val photos = uris.filter { uri ->
            val type = try {
                activity.contentResolver.getType(uri)
            } catch (_: SecurityException) {
                null
            }
            isSharedPhoto(uri.scheme, type)
        }
        if (photos.size < uris.size || uris.isEmpty()) toast(R.string.share_failed)
        return photos
    }
}
