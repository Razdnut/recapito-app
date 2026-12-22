package dev.recapito.app.net

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// Intent: SCR-22 piece 8, "links and remote images open only on tap": a sender's link may open only as a web page.
class LinkPolicyTest {
    @Test fun webAddressesOpen() {
        assertTrue(LinkPolicy.openable("https://status.example.com/incidents/42?x=1#top"))
        assertTrue(LinkPolicy.openable(" http://nas.local:8080/ "))
    }

    @Test fun otherSchemesNeverOpen() {
        for (a in listOf("javascript:alert(1)", "intent://scan/#Intent;scheme=zxing;end", "tel:+390123456789", "file:///sdcard/a.txt",
            "content://contacts/people", "market://details?id=x", "sms:123")) assertFalse(a, LinkPolicy.openable(a))
    }

    @Test fun malformedAddressesNeverOpen() {
        for (a in listOf("", "   ", "status.example.com", "https://", "https:///path", "https://a b.example", "https://a.example/\u0000")) {
            assertFalse("'$a'", LinkPolicy.openable(a))
        }
    }
}
