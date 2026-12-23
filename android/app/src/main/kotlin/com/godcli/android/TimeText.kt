package com.godcli.android

import java.time.Duration
import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.DateTimeParseException
import java.time.temporal.ChronoUnit
import java.util.Locale

/* How times are written, without Android. */

fun instantOf(iso: String): Instant? = try {
    if (iso.isEmpty()) null else OffsetDateTime.parse(iso).toInstant()
} catch (_: DateTimeParseException) {
    null
}

/** 0 when there is no time. */
fun millis(iso: String): Long = instantOf(iso)?.toEpochMilli() ?: 0

private fun format(time: ZonedDateTime, pattern: String, locale: Locale) = DateTimeFormatter.ofPattern(pattern, locale).format(time)

/** Under a message: the time, with the date when it is of another day. */
fun messageTime(iso: String, now: Instant, zone: ZoneId, locale: Locale): String {
    val time = instantOf(iso)?.atZone(zone) ?: return ""
    val today = now.atZone(zone).toLocalDate()
    return format(
        time,
        when {
            time.toLocalDate() == today -> "HH:mm"
            time.year == today.year -> "d MMM, HH:mm"
            else -> "d MMM yyyy, HH:mm"
        },
        locale,
    )
}

/** Beside a session: "now", the time, "yesterday", the weekday, the date. */
fun rowTime(iso: String, now: Instant, zone: ZoneId, locale: Locale, justNow: String, yesterday: String): String {
    val instant = instantOf(iso) ?: return ""
    val time = instant.atZone(zone)
    val days = ChronoUnit.DAYS.between(time.toLocalDate(), now.atZone(zone).toLocalDate())
    return when {
        Duration.between(instant, now).seconds < 60 -> justNow
        days <= 0 -> format(time, "HH:mm", locale)
        days == 1L -> yesterday
        days < 7 -> format(time, "EEE", locale)
        else -> format(time, "d MMM", locale)
    }
}

/** When a plan limit starts again: in how long within a day, else the day and time. */
sealed interface ResetTime {
    data class Minutes(val count: Int) : ResetTime
    data class Hours(val count: Int) : ResetTime
    data class At(val text: String) : ResetTime
}

fun resetTime(iso: String, now: Instant, zone: ZoneId, locale: Locale): ResetTime? {
    val instant = instantOf(iso) ?: return null
    val minutes = Math.round(Duration.between(now, instant).seconds / 60.0).toInt().coerceAtLeast(0)
    return when {
        minutes < 60 -> ResetTime.Minutes(minutes)
        minutes < 24 * 60 -> ResetTime.Hours(Math.round(minutes / 60.0).toInt())
        minutes < 7 * 24 * 60 -> ResetTime.At(format(instant.atZone(zone), "EEEE HH:mm", locale))
        else -> ResetTime.At(format(instant.atZone(zone), "d MMM HH:mm", locale))
    }
}
