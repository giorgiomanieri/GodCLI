package com.godcli.android

import android.Manifest
import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import kotlin.concurrent.thread
import org.json.JSONException
import org.json.JSONObject
import org.unifiedpush.android.connector.FailedReason
import org.unifiedpush.android.connector.PushService
import org.unifiedpush.android.connector.UnifiedPush
import org.unifiedpush.android.connector.data.PushEndpoint
import org.unifiedpush.android.connector.data.PushMessage

object NotificationTarget {
    private val SESSION_ID = Regex("[A-Za-z0-9_-]+")

    /** The page a notification opens: GodCLI has no page per session, so always the start page. */
    @Suppress("UNUSED_PARAMETER")
    fun path(sessionId: String?): String = "/"

    /** The address a session's notifications are matched against (see isSeen). Any app could ask for one: nothing but a session's id goes through. */
    private fun sessionPath(sessionId: String?): String = if (sessionId != null && SESSION_ID.matches(sessionId)) "/session/$sessionId" else "/"

    /** Whether the page at `path` shows the session a notification is about: its tag is `provider:session:code`, or the session alone. */
    fun isSeen(tag: String?, path: String?): Boolean {
        val sessionId = path?.substringAfter("/session/", "").orEmpty()
        val parts = tag.orEmpty().split(':')
        return sessionId.isNotEmpty() && (parts.getOrNull(1) ?: parts[0]) == sessionId
    }

    /** For a "dismiss" message (the session was seen on the computer): the page whose notifications go. Null for a notification to show. */
    fun dismissedPath(message: JSONObject): String? =
        if (message.optString("type") == "dismiss") sessionPath(message.optJSONObject("data")?.optString("sessionId")) else null
}

/** The notifications of the paired computer: they come through Google, encrypted for this phone. */
object Notifications {
    enum class State { BLOCKED, WAITING, ACTIVE, NO_GOOGLE_SERVICES }

    const val SESSION_EXTRA = "session"
    const val PROVIDER_EXTRA = "provider"
    private const val CHANNEL = "sessions"

    fun state(context: Context): State {
        val manager = manager(context)
        return when {
            !manager.areNotificationsEnabled() || channel(context).importance == NotificationManager.IMPORTANCE_NONE -> State.BLOCKED
            else -> State.entries.find { it.name == preferences(context).getString("state", null) } ?: State.WAITING
        }
    }

    /** At every start: Google can change the address, and the computer forget it. */
    fun register(context: Context, vapidPublicKey: String) {
        val preferences = preferences(context)
        val previous = preferences.getString("instance", null)
        preferences.edit().putString("instance", vapidPublicKey).apply()
        try {
            UnifiedPush.saveDistributor(context, context.packageName)
            // An address belongs to one computer's key: each computer has its own registration.
            UnifiedPush.register(context, instance = vapidPublicKey, vapid = vapidPublicKey)
            if (previous != null && previous != vapidPublicKey) UnifiedPush.unregister(context, previous)
        } catch (_: UnifiedPush.VapidNotValidException) {
            setState(context, State.WAITING)
        }
    }

    /** Whether to ask for the permission now: once for each pairing. */
    fun shouldAsk(context: Context): Boolean {
        if (Build.VERSION.SDK_INT < 33 || context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) return false
        val preferences = preferences(context)
        if (preferences.getBoolean("hasAsked", false)) return false
        preferences.edit().putBoolean("hasAsked", true).apply()
        return true
    }

    /** After a new pairing: nothing known about the previous computer still holds. */
    fun startOver(context: Context) = preferences(context).edit().remove("hasAsked").remove("state").apply()

    fun isCurrent(context: Context, instance: String) = preferences(context).getString("instance", null) == instance

    fun setState(context: Context, state: State) = preferences(context).edit().putString("state", state.name).apply()

    // Without the permission Android drops the notification by itself.
    @SuppressLint("NotificationPermission")
    fun show(context: Context, message: JSONObject) {
        val data = message.optJSONObject("data") ?: JSONObject()
        val tag = data.optString("tag").ifEmpty { data.optString("sessionId") }
        val open = Intent(context, ChatActivity::class.java)
            .putExtra(SESSION_EXTRA, data.optString("sessionId"))
            .putExtra(PROVIDER_EXTRA, data.optString("provider"))
        val text = message.optString("body")
        val notification = Notification.Builder(context, channel(context).id)
            .setSmallIcon(R.drawable.ic_notification)
            .setColor(context.getColor(R.color.accent))
            .setContentTitle(message.optString("title").ifEmpty { context.getString(R.string.app_name) })
            .setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context, tag.hashCode(), open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
            .build()
        manager(context).notify(tag, 0, notification)
    }

    /** Android removes only the notification that was tapped: the others of a session the person is looking at go here. */
    fun clearSeen(context: Context, path: String?) {
        val manager = manager(context)
        for (shown in manager.activeNotifications) {
            if (NotificationTarget.isSeen(shown.tag, path)) manager.cancel(shown.tag, shown.id)
        }
    }

    private fun channel(context: Context): NotificationChannel {
        manager(context).createNotificationChannel(NotificationChannel(CHANNEL, context.getString(R.string.notifications), NotificationManager.IMPORTANCE_HIGH))
        return manager(context).getNotificationChannel(CHANNEL)
    }

    private fun manager(context: Context) = context.getSystemService(NotificationManager::class.java)

    private fun preferences(context: Context) = context.getSharedPreferences("notifications", Context.MODE_PRIVATE)
}

/** Woken by Google's services, also when the app is closed. */
class PushReceiver : PushService() {
    override fun onNewEndpoint(endpoint: PushEndpoint, instance: String) {
        val keys = endpoint.pubKeySet ?: return
        if (!Notifications.isCurrent(this, instance)) return
        thread {
            val pairing = PairingStore(this).load() ?: return@thread
            val isRegistered = PcClient(pairing.origin, pairing.key).registerPush(endpoint.url, keys.pubKey, keys.auth)
            Notifications.setState(this, if (isRegistered) Notifications.State.ACTIVE else Notifications.State.WAITING)
        }
    }

    override fun onMessage(message: PushMessage, instance: String) {
        if (!message.decrypted || !Notifications.isCurrent(this, instance)) return
        try {
            val content = JSONObject(String(message.content))
            val dismissed = NotificationTarget.dismissedPath(content)
            if (dismissed != null) Notifications.clearSeen(this, dismissed) else Notifications.show(this, content)
        } catch (_: JSONException) {
            // Not from GodCLI.
        }
    }

    override fun onRegistrationFailed(reason: FailedReason, instance: String) {
        Notifications.setState(this, if (reason == FailedReason.NETWORK) Notifications.State.WAITING else Notifications.State.NO_GOOGLE_SERVICES)
    }

    override fun onUnregistered(instance: String) {
        if (Notifications.isCurrent(this, instance)) Notifications.setState(this, Notifications.State.WAITING)
    }
}
