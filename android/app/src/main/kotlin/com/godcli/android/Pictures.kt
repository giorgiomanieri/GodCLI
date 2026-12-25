package com.godcli.android

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import androidx.exifinterface.media.ExifInterface
import android.media.MediaMetadataRetriever
import android.os.Handler
import android.os.Looper
import android.util.Base64
import android.util.LruCache
import android.widget.ImageView
import java.io.ByteArrayInputStream
import java.io.IOException
import java.util.concurrent.Executors

/** A picture or video the chat shows: from the computer ([address]) or inline ([data], base64). */
data class Media(val address: String, val name: String, val isVideo: Boolean, val data: String = "") {
    val cacheKey get() = address.ifEmpty { "data:${data.length}:${data.hashCode()}" }
}

/** Never more than [maxSide] pixels on a side, turned as the camera says. Null when the bytes are no picture. */
fun decodePicture(bytes: ByteArray, maxSide: Int): Bitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    if (bounds.outWidth <= 0) return null
    val options = BitmapFactory.Options().apply { inSampleSize = sampleSize(bounds.outWidth, bounds.outHeight, maxSide) }
    val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options) ?: return null
    val turn = try {
        when (ExifInterface(ByteArrayInputStream(bytes)).getAttributeInt(ExifInterface.TAG_ORIENTATION, 0)) {
            ExifInterface.ORIENTATION_ROTATE_90 -> 90f
            ExifInterface.ORIENTATION_ROTATE_180 -> 180f
            ExifInterface.ORIENTATION_ROTATE_270 -> 270f
            else -> 0f
        }
    } catch (_: IOException) {
        0f
    }
    return if (turn == 0f) bitmap else Bitmap.createBitmap(bitmap, 0, 0, bitmap.width, bitmap.height, Matrix().apply { postRotate(turn) }, true)
}

/** The power of two that brings the longer side under [maxSide]. */
fun sampleSize(width: Int, height: Int, maxSide: Int): Int {
    var sample = 1
    while (maxOf(width, height) / sample > maxSide) sample *= 2
    return sample
}

/** High enough that a tall board or a screenshot is not halved: the tiles are as wide as the screen. */
private const val THUMB_SIDE = 2600

/** Loads the thumbnails of the chat in the background, and keeps them. */
class Pictures(private val api: Api) {
    class Thumb(val bitmap: Bitmap, val durationMs: Long = 0)

    private val main = Handler(Looper.getMainLooper())
    private val pool = Executors.newFixedThreadPool(3)
    private val cache = object : LruCache<String, Thumb>((Runtime.getRuntime().maxMemory() / 8).toInt()) {
        override fun sizeOf(key: String, value: Thumb) = value.bitmap.allocationByteCount
    }

    /** The bytes of a picture: not for the main thread. */
    fun bytes(media: Media): ByteArray = if (media.data.isNotEmpty()) Base64.decode(media.data, Base64.DEFAULT) else api.bytes(media.address)

    fun thumb(media: Media, into: ImageView, onDone: (Thumb?) -> Unit = {}) {
        val key = media.cacheKey
        into.tag = key
        cache.get(key)?.let {
            into.setImageBitmap(it.bitmap)
            onDone(it)
            return
        }
        pool.execute {
            val thumb = try {
                if (media.isVideo) frame(media) else decodePicture(bytes(media), THUMB_SIDE)?.let { Thumb(it) }
            } catch (_: Exception) {
                // A file gone, or not what its name says.
                null
            }
            main.post {
                if (thumb != null) cache.put(key, thumb)
                if (into.tag != key) return@post
                if (thumb != null) into.setImageBitmap(thumb.bitmap)
                onDone(thumb)
            }
        }
    }

    /** The picture near its own size, for looking at it closely: after its thumbnail is in [into]. */
    fun sharpen(media: Media, into: ImageView) {
        val key = media.cacheKey
        pool.execute {
            val full = try {
                decodePicture(bytes(media), 4096)
            } catch (_: Exception) {
                // The thumbnail stays.
                null
            }
            main.post { if (full != null && into.tag == key) into.setImageBitmap(full) }
        }
    }

    private fun frame(media: Media): Thumb? {
        val address = api.url(media.address)
        val retriever = MediaMetadataRetriever()
        return try {
            retriever.setDataSource(address, if (api.isPaired(address)) mapOf("Cookie" to api.cookie) else emptyMap())
            val duration = retriever.extractMetadata(MediaMetadataRetriever.METADATA_KEY_DURATION)?.toLongOrNull() ?: 0
            retriever.getFrameAtTime(0)?.let { full ->
                val scale = minOf(1f, 900f / maxOf(full.width, full.height))
                Thumb(Bitmap.createScaledBitmap(full, (full.width * scale).toInt().coerceAtLeast(1), (full.height * scale).toInt().coerceAtLeast(1), true), duration)
            }
        } finally {
            retriever.release()
        }
    }

    fun close() = pool.shutdown()
}
