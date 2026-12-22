package dev.recapito.app.diagnostics

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

// Intent: SCR-22 piece 8, "battery diagnostics": the screen names what stops an always-on connection and where to fix it.
class BatteryDiagnosisTest {
    private val fine = BatteryFacts(unrestricted = true, backgroundRestricted = false, standbyBucket = BatteryDiagnosis.BUCKET_ACTIVE, notificationsAllowed = true)

    private fun find(f: BatteryFacts, label: String) = BatteryDiagnosis.diagnose(f).first { it.label == label }

    @Test fun anUnrestrictedPhoneNeedsNoAttention() {
        assertFalse(BatteryDiagnosis.needsAttention(BatteryDiagnosis.diagnose(fine)))
    }

    @Test fun restrictedBackgroundUseIsADangerFixedInAppSettings() {
        val f = find(fine.copy(backgroundRestricted = true), "Background use")
        assertEquals(Severity.Danger, f.severity)
        assertEquals(Fix.AppSettings, f.fix)
    }

    @Test fun batteryOptimisationWarnsAndPointsToTheBatteryList() {
        val f = find(fine.copy(unrestricted = false), "Battery optimisation")
        assertEquals(Severity.Warn, f.severity)
        assertEquals(Fix.BatterySettings, f.fix)
    }

    @Test fun onlyRareAndRestrictedBucketsWarn() {
        assertEquals(Severity.Ok, find(fine.copy(standbyBucket = BatteryDiagnosis.BUCKET_FREQUENT), "Standby bucket").severity)
        assertEquals(Severity.Warn, find(fine.copy(standbyBucket = BatteryDiagnosis.BUCKET_RARE), "Standby bucket").severity)
        assertEquals(Severity.Warn, find(fine.copy(standbyBucket = BatteryDiagnosis.BUCKET_RESTRICTED), "Standby bucket").severity)
        assertEquals("Restricted", BatteryDiagnosis.bucketName(BatteryDiagnosis.BUCKET_RESTRICTED))
    }

    @Test fun androidWithoutBucketsLeavesTheRowOut() {
        assertTrue(BatteryDiagnosis.diagnose(fine.copy(standbyBucket = null)).none { it.label == "Standby bucket" })
    }

    @Test fun notificationsOffWarnsWithTheNotificationShortcut() {
        val f = find(fine.copy(notificationsAllowed = false), "Notifications")
        assertEquals(Severity.Warn, f.severity)
        assertEquals(Fix.NotificationSettings, f.fix)
        assertNull(find(fine, "Notifications").fix)
    }
}
