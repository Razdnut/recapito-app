package dev.recapito.app.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Test

// Intent: piece 6 pairing by address or QR; the QR payload format is the admin API's `qr_payload`.
class UrlAndLinkTest {
    @Test fun bareHostGetsHttpsAndTrailingSlashIsDropped() {
        assertEquals("https://push.example.com", UrlPolicy.normalize(" push.example.com/ ", false))
    }

    @Test fun cleartextOnlyWhenAllowed() {
        assertThrows(UrlPolicy.Invalid::class.java) { UrlPolicy.normalize("http://10.0.2.2:8080", false) }
        assertEquals("http://10.0.2.2:8080", UrlPolicy.normalize("http://10.0.2.2:8080", true))
    }

    @Test fun credentialsQueryAndFragmentInTheAddressAreRefused() {
        for (bad in listOf("https://u:p@host", "https://host?x=1", "https://host#f", "", "ftp://host")) {
            assertThrows(bad, UrlPolicy.Invalid::class.java) { UrlPolicy.normalize(bad, true) }
        }
    }

    @Test fun serverEmittedQrPayloadParses() {
        val raw = "recapito://pair?server=https%3A%2F%2Fpush.example.com&token=rcp_pair_abc"
        assertEquals(PairingPayload("https://push.example.com", "rcp_pair_abc"), PairingLink.parse(raw))
    }

    @Test fun otherSchemesAndIncompletePayloadsAreRejected() {
        assertNull(PairingLink.parse("https://pair?server=a&token=b"))
        assertNull(PairingLink.parse("recapito://pair?server=https%3A%2F%2Fa"))
        assertNull(PairingLink.parse("recapito://other?server=a&token=b"))
        assertNull(PairingLink.parse("not a url"))
    }
}
