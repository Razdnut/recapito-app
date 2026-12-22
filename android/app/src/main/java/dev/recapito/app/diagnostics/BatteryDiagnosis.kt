package dev.recapito.app.diagnostics

import android.app.ActivityManager
import android.app.usage.UsageStatsManager
import android.content.Context
import android.os.Build
import android.os.PowerManager

/** What Android currently says about how freely this app may run in the background. */
data class BatteryFacts(
    /** True when the app is exempt from battery optimisation (Doze and app standby). */
    val unrestricted: Boolean,
    /** True when the user chose "Restricted" for the app, which stops background work and starts at boot. */
    val backgroundRestricted: Boolean,
    /** UsageStatsManager.STANDBY_BUCKET_* of the app, or null before Android 9. */
    val standbyBucket: Int?,
    val notificationsAllowed: Boolean,
)

enum class Fix { BatterySettings, AppSettings, NotificationSettings }

enum class Severity { Ok, Warn, Danger }

data class Finding(val label: String, val value: String, val severity: Severity, val advice: String? = null, val fix: Fix? = null)

object BatteryDiagnosis {
    const val BUCKET_EXEMPTED = 5
    const val BUCKET_ACTIVE = 10
    const val BUCKET_WORKING_SET = 20
    const val BUCKET_FREQUENT = 30
    const val BUCKET_RARE = 40
    const val BUCKET_RESTRICTED = 45

    fun bucketName(bucket: Int): String = when {
        bucket <= BUCKET_EXEMPTED -> "Exempted"
        bucket <= BUCKET_ACTIVE -> "Active"
        bucket <= BUCKET_WORKING_SET -> "Working set"
        bucket <= BUCKET_FREQUENT -> "Frequent"
        bucket <= BUCKET_RARE -> "Rare"
        else -> "Restricted"
    }

    /**
     * Findings in the order they are shown, worst problem first inside each kind. The always-on connection
     * is a foreground service, which Android keeps running while the phone is awake; what these checks
     * catch is the phone stopping it when idle, or a maker's setting that kills it.
     */
    fun diagnose(f: BatteryFacts): List<Finding> = buildList {
        if (f.backgroundRestricted) {
            add(Finding("Background use", "Restricted", Severity.Danger,
                "Android blocks Recapito from running in the background, so messages stop arriving while the app is closed. Allow background use in the app's battery settings.",
                Fix.AppSettings))
        } else {
            add(Finding("Background use", "Allowed", Severity.Ok))
        }
        if (f.unrestricted) {
            add(Finding("Battery optimisation", "Not optimised", Severity.Ok))
        } else {
            add(Finding("Battery optimisation", "Optimised", Severity.Warn,
                "When the phone sits idle, Android may pause the connection and delay messages until you pick it up. Choose Recapito in the list and set it to Don't optimise.",
                Fix.BatterySettings))
        }
        val bucket = f.standbyBucket
        if (bucket != null) {
            val sev = if (bucket >= BUCKET_RARE) Severity.Warn else Severity.Ok
            add(Finding("Standby bucket", bucketName(bucket), sev,
                if (sev == Severity.Warn) "Android treats Recapito as rarely used and limits its background work. Opening the app, or exempting it from battery optimisation, moves it back up." else null,
                if (sev == Severity.Warn) Fix.BatterySettings else null))
        }
        if (f.notificationsAllowed) {
            add(Finding("Notifications", "Allowed", Severity.Ok))
        } else {
            add(Finding("Notifications", "Off", Severity.Warn,
                "Messages are still received and stored, but nothing alerts you.", Fix.NotificationSettings))
        }
    }

    /** True when something needs attention, so the screen can lead with a notice. */
    fun needsAttention(findings: List<Finding>) = findings.any { it.severity != Severity.Ok }

    fun read(context: Context, notificationsAllowed: Boolean): BatteryFacts {
        val power = context.getSystemService(PowerManager::class.java)
        val activity = context.getSystemService(ActivityManager::class.java)
        val bucket = if (Build.VERSION.SDK_INT >= 28) context.getSystemService(UsageStatsManager::class.java)?.appStandbyBucket else null
        return BatteryFacts(
            unrestricted = power.isIgnoringBatteryOptimizations(context.packageName),
            backgroundRestricted = Build.VERSION.SDK_INT >= 28 && activity.isBackgroundRestricted,
            standbyBucket = bucket,
            notificationsAllowed = notificationsAllowed,
        )
    }
}
