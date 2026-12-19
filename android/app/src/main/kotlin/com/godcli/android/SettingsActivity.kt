package com.godcli.android

import android.content.Intent
import android.os.Bundle
import android.provider.Settings
import android.view.View
import android.widget.Button
import android.widget.Switch
import android.widget.TextView
import androidx.fragment.app.FragmentActivity
import java.util.concurrent.Executors

/** What concerns this phone only; everything else is in GodCLI's own settings. Opened from there and from ChatActivity. */
class SettingsActivity : FragmentActivity() {
    private val lock by lazy { findViewById<Switch>(R.id.lock) }
    private val updates = Executors.newSingleThreadExecutor()
    private val confirm = AppLock.register(this) { isConfirmed ->
        if (isConfirmed) AppLock.setEnabled(this, !AppLock.isEnabled(this))
        showState()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_settings)
        keepClearOfSystem(findViewById(R.id.root))
        findViewById<View>(R.id.back).setOnClickListener { finish() }
        findViewById<TextView>(R.id.version).text = getString(R.string.version, BuildConfig.VERSION_NAME)
        findViewById<View>(R.id.pair_again).setOnClickListener { startActivity(Intent(this, PairActivity::class.java)) }
        findViewById<View>(R.id.notifications_open).setOnClickListener {
            startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName))
        }
        findViewById<Button>(R.id.update_check).setOnClickListener { checkForUpdate() }
        val automatic = findViewById<Switch>(R.id.update_auto)
        automatic.isChecked = AppUpdate(applicationContext).isAutomatic
        automatic.setOnCheckedChangeListener { _, isChecked -> AppUpdate(applicationContext).isAutomatic = isChecked }
        // Both ways ask first: whoever finds the app open cannot take the lock away.
        lock.setOnClickListener {
            lock.isChecked = AppLock.isEnabled(this)
            AppLock.question(this)?.let(confirm::launch)
        }
    }

    override fun onDestroy() {
        super.onDestroy()
        updates.shutdown()
    }

    /** Looks for a newer app now, and offers it as the chat does. */
    private fun checkForUpdate() {
        val button = findViewById<Button>(R.id.update_check)
        val state = findViewById<TextView>(R.id.update_state)
        button.isEnabled = false
        state.visibility = View.VISIBLE
        state.setText(R.string.update_checking)
        val update = AppUpdate(applicationContext)
        updates.execute {
            val result = update.check()
            runOnUiThread {
                if (isFinishing || isDestroyed) return@runOnUiThread
                button.isEnabled = true
                when (result) {
                    is UpdateCheck.Ready -> {
                        state.visibility = View.GONE
                        update.offer(this, result.apk, updates)
                    }
                    UpdateCheck.UpToDate -> state.text = getString(R.string.update_none, BuildConfig.VERSION_NAME)
                    UpdateCheck.Unreachable -> state.setText(R.string.update_unreachable)
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        showState()
    }

    private fun showState() {
        findViewById<TextView>(R.id.computer).text = PairingStore(this).load()?.host ?: getString(R.string.not_paired)
        lock.isChecked = AppLock.isEnabled(this)
        lock.isEnabled = AppLock.canUse(this)
        findViewById<View>(R.id.lock_unavailable).visibility = if (lock.isEnabled) View.GONE else View.VISIBLE
        val state = Notifications.state(this)
        findViewById<TextView>(R.id.notifications_state).setText(
            when (state) {
                Notifications.State.BLOCKED -> R.string.notifications_blocked
                Notifications.State.WAITING -> R.string.notifications_waiting
                Notifications.State.ACTIVE -> R.string.notifications_active
                Notifications.State.NO_GOOGLE_SERVICES -> R.string.notifications_no_google
            },
        )
        findViewById<View>(R.id.notifications_open).visibility = if (state == Notifications.State.BLOCKED) View.VISIBLE else View.GONE
    }
}
