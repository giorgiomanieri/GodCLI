package com.godcli.android

import android.content.Intent
import android.os.Bundle
import android.provider.Settings
import android.view.View
import android.widget.Switch
import android.widget.TextView
import androidx.fragment.app.FragmentActivity

/** What concerns this phone only; everything else is in GodCLI's own settings. Opened from there and from ChatActivity. */
class SettingsActivity : FragmentActivity() {
    private val lock by lazy { findViewById<Switch>(R.id.lock) }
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
        // Both ways ask first: whoever finds the app open cannot take the lock away.
        lock.setOnClickListener {
            lock.isChecked = AppLock.isEnabled(this)
            AppLock.question(this)?.let(confirm::launch)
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
