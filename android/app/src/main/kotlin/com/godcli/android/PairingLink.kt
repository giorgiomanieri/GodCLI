package com.godcli.android

/** What the QR code on the computer says: its address, and the code that gives this phone its key. */
data class PairingLink(val host: String, val code: String) {
    companion object {
        private val LINK = Regex("""godcli://pair\?host=((?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9])&code=([A-Za-z0-9_-]{22})""")

        fun parse(text: String): PairingLink? =
            LINK.matchEntire(text.trim())?.destructured?.let { (host, code) -> PairingLink(host, code) }
    }
}
