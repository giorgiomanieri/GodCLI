package com.godcli.android

import android.content.Intent
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.provider.Settings
import android.view.View
import android.widget.Switch
import android.widget.TextView
import java.util.concurrent.Executors

/** What concerns this phone only; everything else is in GodCLI's own settings. Opened from ChatActivity. */
class SettingsActivity : LookActivity() {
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
        findViewById<View>(R.id.update_check).setOnClickListener { checkForUpdate() }
        for ((id, mode) in listOf(R.id.look_system to Look.SYSTEM, R.id.look_light to Look.LIGHT, R.id.look_dark to Look.DARK)) {
            val choice = findViewById<View>(id)
            choice.isSelected = Look.load(this) == mode
            choice.setOnClickListener {
                if (Look.load(this) == mode) return@setOnClickListener
                Look.save(this, mode)
                recreate()
            }
        }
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
        val button = findViewById<View>(R.id.update_check)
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
        checkComputer()
    }

    /** Whether the computer answers, and still knows this phone. */
    private fun checkComputer() {
        val pairing = PairingStore(this).load() ?: return
        updates.execute {
            val found = PcClient(pairing.origin, pairing.key).check()
            runOnUiThread {
                if (isDestroyed) return@runOnUiThread
                val (text, color) = when (found) {
                    is PcState.Reachable -> R.string.connected to R.color.success
                    PcState.Unreachable -> R.string.not_reachable to R.color.warning
                    PcState.Disconnected -> R.string.disconnected to R.color.danger
                }
                findViewById<TextView>(R.id.computer_state).setText(text)
                findViewById<View>(R.id.computer_dot).run {
                    background = GradientDrawable().apply {
                        shape = GradientDrawable.OVAL
                        setColor(getColor(color))
                    }
                    visibility = View.VISIBLE
                }
            }
        }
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
