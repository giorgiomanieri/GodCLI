package com.godcli.android

import android.annotation.SuppressLint
import android.app.Activity
import android.app.AlertDialog
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.os.Build
import android.widget.Toast
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.Executor
import org.json.JSONException
import org.json.JSONObject

private const val HOUR_MS = 3_600_000L

/** What the latest release says of its app, in GodCLI-Android.json (scripts/build-android.mjs). */
data class AppRelease(val versionCode: Int, val sha256: String) {
    companion object {
        private val SHA256 = Regex("[0-9a-f]{64}")

        fun parse(text: String): AppRelease? = try {
            JSONObject(text).run { AppRelease(getInt("versionCode"), getString("sha256")) }.takeIf { SHA256.matches(it.sha256) }
        } catch (_: JSONException) {
            null
        }
    }
}

/** What a search for a newer app found. */
sealed interface UpdateCheck {
    /** A newer app, downloaded and whole, ready to install. */
    data class Ready(val apk: File) : UpdateCheck
    data object UpToDate : UpdateCheck
    /** No network, or GitHub did not answer. */
    data object Unreachable : UpdateCheck
}

/** Whoever says "later" is asked again the next day. */
fun isTimeToAsk(askedAt: Long, now: Long): Boolean = now - askedAt !in 0 until 24 * HOUR_MS

/**
 * Keeps the app up to date from GodCLI's releases on GitHub: finds and
 * downloads a newer one by itself, and installs it when the person says so.
 * Android takes it only if it is signed with the key of the app it replaces.
 */
class AppUpdate(private val context: Context) {
    private val preferences = context.getSharedPreferences("update", Context.MODE_PRIVATE)
    private val folder = File(context.cacheDir, "update")

    /** Whether the chat looks by itself each time the app opens: the switch of the settings, on until turned off. */
    var isAutomatic: Boolean
        get() = preferences.getBoolean("automatic", true)
        set(value) = preferences.edit().putBoolean("automatic", value).apply()

    /** The newer app, downloaded and whole; null when there is none, it is not time to ask, or the person looks only by hand. Blocks: not for the main thread. */
    fun fetch(): File? {
        if (!isAutomatic) return null
        val now = System.currentTimeMillis()
        if (!isTimeToAsk(preferences.getLong("askedAt", 0), now) || now - preferences.getLong("checkedAt", 0) in 0 until HOUR_MS) return null
        return (check() as? UpdateCheck.Ready)?.apk
    }

    /** Looks now, whenever it last looked or asked: the "Check for updates" button of the settings. Blocks: not for the main thread. */
    fun check(): UpdateCheck = try {
        val release = AppRelease.parse(open("GodCLI-Android.json") { it.reader().readText() })
        val apk = if (release != null && release.versionCode > BuildConfig.VERSION_CODE) download(release) else null
        if (apk == null) {
            folder.deleteRecursively()
            preferences.edit().putLong("checkedAt", System.currentTimeMillis()).apply()
            // A newer app whose download did not come out whole is tried again at the next look.
            if (release != null && release.versionCode > BuildConfig.VERSION_CODE) UpdateCheck.Unreachable else UpdateCheck.UpToDate
        } else {
            // One that is ready is looked up again until it can be proposed.
            UpdateCheck.Ready(apk)
        }
    } catch (_: IOException) {
        // No network, or no app in the latest release.
        UpdateCheck.Unreachable
    }

    /** The question before the install, from the chat and the settings: Android closes the app to replace it. */
    fun offer(activity: Activity, apk: File, worker: Executor) {
        noteAsked()
        AlertDialog.Builder(activity)
            .setTitle(R.string.update_title)
            .setMessage(R.string.update_text)
            .setNegativeButton(R.string.update_later, null)
            .setPositiveButton(R.string.update_now) { _, _ ->
                worker.execute {
                    try {
                        install(apk)
                    } catch (_: IOException) {
                        activity.runOnUiThread { Toast.makeText(activity, R.string.update_failed, Toast.LENGTH_LONG).show() }
                    }
                }
            }
            .show()
    }

    fun noteAsked() = preferences.edit().putLong("askedAt", System.currentTimeMillis()).apply()

    private fun download(release: AppRelease): File? {
        val apk = File(folder, "${release.sha256}.apk")
        if (apk.exists()) return apk
        folder.deleteRecursively()
        folder.mkdirs()
        val part = File(folder, "part")
        val digest = MessageDigest.getInstance("SHA-256")
        open("GodCLI-Android.apk") { input ->
            part.outputStream().use { output ->
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    val size = input.read(buffer)
                    if (size < 0) break
                    digest.update(buffer, 0, size)
                    output.write(buffer, 0, size)
                }
            }
        }
        // Another one when a release came out between the two files: the next check gets both.
        val isWhole = digest.digest().joinToString("") { "%02x".format(it) } == release.sha256
        return apk.takeIf { isWhole && part.renameTo(it) }
    }

    private fun <T> open(name: String, read: (java.io.InputStream) -> T): T {
        val connection = URL("${BuildConfig.UPDATE_URL}/$name").openConnection() as HttpURLConnection
        try {
            connection.connectTimeout = 15_000
            connection.readTimeout = 30_000
            if (connection.responseCode != 200) throw IOException("HTTP ${connection.responseCode}")
            return connection.inputStream.use(read)
        } finally {
            connection.disconnect()
        }
    }

    /** Hands the app to Android, which asks for what it needs and then replaces this one, closing it. Blocks: not for the main thread. */
    @SuppressLint("RequestInstallPackagesPolicy")
    fun install(apk: File) {
        val installer = context.packageManager.packageInstaller
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
        params.setAppPackageName(context.packageName)
        // From the second time on, Android asks nothing more.
        if (Build.VERSION.SDK_INT >= 31) params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
        installer.openSession(installer.createSession(params)).use { session ->
            session.openWrite("app", 0, apk.length()).use { output ->
                apk.inputStream().use { it.copyTo(output) }
                session.fsync(output)
            }
            val result = Intent(context, AppUpdateReceiver::class.java)
            // Android writes the outcome into it.
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
            session.commit(PendingIntent.getBroadcast(context, 0, result, flags).intentSender)
        }
    }
}

/** What Android says while it installs an update. */
class AppUpdateReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                @Suppress("DEPRECATION")
                val question = intent.getParcelableExtra<Intent>(Intent.EXTRA_INTENT) ?: return
                context.startActivity(question.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
            }
            PackageInstaller.STATUS_SUCCESS, PackageInstaller.STATUS_FAILURE_ABORTED -> Unit
            else -> Toast.makeText(context, R.string.update_failed, Toast.LENGTH_LONG).show()
        }
    }
}
