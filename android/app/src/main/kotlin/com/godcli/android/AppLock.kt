package com.godcli.android

import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import androidx.activity.result.ActivityResultCaller
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts

/** The optional lock: the phone's own fingerprint, face or code before the chat shows. */
object AppLock {
    private const val AWAY_LIMIT_MS = 5 * 60_000L

    /** When the open app was last left. Forgotten with the app's process, so a new start always asks. */
    private var lastLeftAt: Long? = null

    fun isNeeded(isEnabled: Boolean, lastLeftAt: Long?, now: Long): Boolean =
        isEnabled && (lastLeftAt == null || now - lastLeftAt >= AWAY_LIMIT_MS)

    fun isNeededNow(context: Context) = isNeeded(isEnabled(context), lastLeftAt, SystemClock.elapsedRealtime())

    fun rememberLeaving() {
        lastLeftAt = SystemClock.elapsedRealtime()
    }

    /** Off as well when the phone has lost its own screen lock: nothing could open this one. */
    fun isEnabled(context: Context) = preferences(context).getBoolean("isEnabled", false) && canUse(context)

    fun setEnabled(context: Context, isEnabled: Boolean) = preferences(context).edit().putBoolean("isEnabled", isEnabled).apply()

    fun canUse(context: Context) = keyguard(context).isDeviceSecure

    fun register(caller: ActivityResultCaller, onAnswer: (isConfirmed: Boolean) -> Unit): ActivityResultLauncher<Intent> =
        caller.registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { onAnswer(it.resultCode == android.app.Activity.RESULT_OK) }

    // The newer dialog has a different form for each version of Android; this screen is the same in all of them.
    @Suppress("DEPRECATION")
    fun question(context: Context): Intent? = keyguard(context).createConfirmDeviceCredentialIntent(context.getString(R.string.app_name), context.getString(R.string.unlock_text))

    private fun keyguard(context: Context) = context.getSystemService(KeyguardManager::class.java)

    private fun preferences(context: Context) = context.getSharedPreferences("lock", Context.MODE_PRIVATE)
}
