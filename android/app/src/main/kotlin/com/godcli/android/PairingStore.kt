package com.godcli.android

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** The computer this phone is connected to, and the key that opens it. */
data class Pairing(val host: String, val key: String) {
    val origin get() = "https://$host"
}

/** Keeps the pairing on this phone, with the key encrypted by one that never leaves Android's keystore. */
class PairingStore(context: Context) {
    private val preferences = context.getSharedPreferences("pairing", Context.MODE_PRIVATE)

    fun load(): Pairing? {
        val host = preferences.getString("host", null) ?: return null
        val sealed = preferences.getString("key", null)?.split(":") ?: return null
        return try {
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.DECRYPT_MODE, sealingKey(), GCMParameterSpec(128, Base64.decode(sealed[0], Base64.NO_WRAP)))
            Pairing(host, String(cipher.doFinal(Base64.decode(sealed[1], Base64.NO_WRAP))))
        } catch (_: Exception) {
            // Some phones lose or break their keystore, each with an error of its own.
            null
        }
    }

    /** Replaces the pairing there was. Whether it worked: some phones have a broken keystore. */
    fun save(pairing: Pairing): Boolean = try {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, sealingKey())
        val sealed = listOf(cipher.iv, cipher.doFinal(pairing.key.toByteArray())).joinToString(":") { Base64.encodeToString(it, Base64.NO_WRAP) }
        preferences.edit().putString("host", pairing.host).putString("key", sealed).commit()
    } catch (_: Exception) {
        false
    }

    private fun sealingKey(): SecretKey {
        val keystore = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (keystore.getKey(ALIAS, null) as SecretKey?)?.let { return it }
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").apply {
            init(
                KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    .setKeySize(256)
                    .build(),
            )
        }.generateKey()
    }

    private companion object {
        const val ALIAS = "pairing"
        const val TRANSFORMATION = "AES/GCM/NoPadding"
    }
}
