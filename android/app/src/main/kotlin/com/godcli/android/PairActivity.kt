package com.godcli.android

import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.View
import android.widget.Button
import android.widget.EditText
import android.widget.TextView
import androidx.core.widget.doAfterTextChanged
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import java.io.File
import kotlin.concurrent.thread

/** Connects this phone to a computer, with the code it shows. The pairing there was stays until a new one works. */
class PairActivity : LookActivity() {
    private val link by lazy { findViewById<EditText>(R.id.link) }
    private val connect by lazy { findViewById<Button>(R.id.connect) }
    private val scan by lazy { findViewById<View>(R.id.scan) }
    private val message by lazy { findViewById<TextView>(R.id.message) }

    private val scanner = registerForActivityResult(ScanContract()) { result ->
        result.contents?.let { text ->
            link.setText(text)
            // Scanned here on purpose: there is nothing more to confirm.
            pair()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_pair)
        keepClearOfSystem(findViewById(R.id.root))
        link.doAfterTextChanged { text ->
            val host = PairingLink.parse(text.toString())?.host
            connect.text = if (host == null) getString(R.string.pair_connect) else getString(R.string.pair_connect_to, host)
        }
        scan.setOnClickListener {
            scanner.launch(ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setPrompt(getString(R.string.scan_prompt)).setBeepEnabled(false).setOrientationLocked(false))
        }
        connect.setOnClickListener { pair() }
        readLink(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        readLink(intent)
    }

    /** A link from outside is only filled in: any page could open one, so the person sees the address and confirms. */
    private fun readLink(intent: Intent) {
        intent.dataString?.let { link.setText(it) }
    }

    private fun pair() {
        val target = PairingLink.parse(link.text.toString())
        if (target == null) {
            message.setText(R.string.pair_invalid)
            return
        }
        setBusy(true)
        val name = Settings.Global.getString(contentResolver, Settings.Global.DEVICE_NAME) ?: Build.MODEL
        thread {
            val result = PcClient("https://${target.host}", null).claim(target.code, name)
            val isSaved = result is ClaimResult.Paired && PairingStore(this).save(Pairing(target.host, result.key))
            runOnUiThread {
                setBusy(false)
                when {
                    isSaved -> openChat()
                    result is ClaimResult.Paired -> message.setText(R.string.pair_failed)
                    result is ClaimResult.CodeRefused -> message.setText(R.string.pair_refused)
                    else -> message.setText(R.string.pair_unreachable)
                }
            }
        }
    }

    private fun openChat() {
        // Nothing of another computer goes on to this one.
        getSharedPreferences(ChatActivity.LAST_SESSION, MODE_PRIVATE).edit().clear().apply()
        getSharedPreferences("sidebar", MODE_PRIVATE).edit().clear().apply()
        File(cacheDir, "http").deleteRecursively()
        Notifications.startOver(this)
        startActivity(Intent(this, ChatActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK))
        finish()
    }

    private fun setBusy(isBusy: Boolean) {
        listOf(scan, connect, link).forEach { it.isEnabled = !isBusy }
        if (isBusy) message.setText(R.string.pair_connecting)
    }
}
