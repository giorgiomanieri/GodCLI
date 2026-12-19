package com.godcli.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PairingLinkTest {
    private val code = "AAAAAAAAAAAAAAAAAAAA_-"

    @Test fun `reads the link of the QR code`() {
        assertEquals(PairingLink("godcli.example.it", code), PairingLink.parse("  godcli://pair?host=godcli.example.it&code=$code\n"))
    }

    @Test fun `refuses anything else`() {
        listOf(
            "", "godcli.example.it",
            "https://pair?host=godcli.example.it&code=$code",
            "godcli://pair?host=godcli.example.it:8443&code=$code",
            "godcli://pair?host=godcli.example.it/x&code=$code",
            "godcli://pair?host=a@godcli.example.it&code=$code",
            "godcli://pair?host=godcli example.it&code=$code",
            "godcli://pair?host=192.168.1.5&code=$code",
            "godcli://pair?host=localhost&code=$code",
            "godcli://pair?host=godcli.example.it",
            "godcli://pair?host=godcli.example.it&code=short",
            "godcli://pair?host=godcli.example.it&code=$code&host=evil.it",
        ).forEach { assertNull(it, PairingLink.parse(it)) }
    }
}
