package com.godcli.android

import android.Manifest
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.webkit.ValueCallback
import android.webkit.WebChromeClient.FileChooserParams
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.FileProvider
import androidx.fragment.app.FragmentActivity
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/** Whether a photo can go where the page asks for files of these types; no type means any. */
fun takesPhotos(acceptTypes: Array<String>): Boolean {
    val types = acceptTypes.map { it.trim().lowercase(Locale.ROOT) }.filter { it.isNotEmpty() }
    return types.isEmpty() || types.any { it == "*/*" || it.startsWith("image/") || it in setOf(".jpg", ".jpeg") }
}

/** The files the page asks for: a photo taken now or files the phone already has. Used by ChatActivity. */
class FilePicker(private val activity: FragmentActivity) {
    private var callback: ValueCallback<Array<Uri>>? = null
    private var photo: Uri? = null

    private val files = activity.registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val clip = result.data?.clipData
        answer(
            when {
                result.resultCode != FragmentActivity.RESULT_OK -> null
                clip != null -> Array(clip.itemCount) { clip.getItemAt(it).uri }
                else -> result.data?.data?.let { arrayOf(it) }
            },
        )
    }
    private val camera = activity.registerForActivityResult(ActivityResultContracts.TakePicture()) { isTaken ->
        answer(photo?.takeIf { isTaken }?.let { arrayOf(it) })
        photo = null
    }
    // The scanner of the pairing code declares the camera: Android then wants its permission for the camera app too.
    private val cameraPermission = activity.registerForActivityResult(ActivityResultContracts.RequestPermission()) { isGranted ->
        if (isGranted) {
            takePhoto()
        } else {
            Toast.makeText(activity, R.string.camera_blocked, Toast.LENGTH_LONG).show()
            answer(null)
        }
    }

    fun show(newCallback: ValueCallback<Array<Uri>>, params: FileChooserParams) {
        answer(null)
        callback = newCallback
        if (!takesPhotos(params.acceptTypes) || !activity.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            chooseFiles(params)
            return
        }
        AlertDialog.Builder(activity)
            .setItems(arrayOf(activity.getString(R.string.take_photo), activity.getString(R.string.choose_file))) { _, choice ->
                when {
                    choice == 1 -> chooseFiles(params)
                    activity.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED -> takePhoto()
                    else -> cameraPermission.launch(Manifest.permission.CAMERA)
                }
            }
            .setOnCancelListener { answer(null) }
            .show()
    }

    private fun takePhoto() {
        val folder = File(activity.cacheDir, "photos").apply { mkdirs() }
        // The page reads a photo only when it is sent: today's stay.
        folder.listFiles()?.filter { System.currentTimeMillis() - it.lastModified() > DAY_MS }?.forEach { it.delete() }
        val name = SimpleDateFormat("yyyyMMdd-HHmmss", Locale.ROOT).format(Date())
        val target = FileProvider.getUriForFile(activity, "${activity.packageName}.files", File(folder, "photo-$name.jpg"))
        photo = target
        launchOrGiveUp { camera.launch(target) }
    }

    private fun chooseFiles(params: FileChooserParams) {
        val types = params.acceptTypes.filter { "/" in it }.toTypedArray()
        val intent = Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE)
            .setType(types.singleOrNull() ?: "*/*")
            .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, params.mode == FileChooserParams.MODE_OPEN_MULTIPLE)
        if (types.size > 1) intent.putExtra(Intent.EXTRA_MIME_TYPES, types)
        launchOrGiveUp { files.launch(intent) }
    }

    private fun launchOrGiveUp(launch: () -> Unit) = try {
        launch()
    } catch (_: ActivityNotFoundException) {
        Toast.makeText(activity, R.string.no_app, Toast.LENGTH_LONG).show()
        answer(null)
    }

    /** The page waits for an answer before it can ask again. */
    private fun answer(chosen: Array<Uri>?) {
        callback?.onReceiveValue(chosen)
        callback = null
    }

    private companion object {
        const val DAY_MS = 24 * 3_600_000L
    }
}
