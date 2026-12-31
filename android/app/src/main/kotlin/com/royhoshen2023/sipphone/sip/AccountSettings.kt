package com.royhoshen2023.sipphone.sip

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * SIP over TLS isn't offered: MikoPBX's certificate is self-signed and it expects TLS phones as
 * "<extension>-TLS" with SRTP, which the app doesn't do (the same as the iPhone app).
 */
enum class SipTransport(val label: String) {
    UDP("UDP"), TCP("TCP");
}

/** SIP account settings. */
data class AccountSettings(
    val username: String = "",
    val domain: String = "",          // PBX / registrar host or IP, optionally with :port
    val transport: SipTransport = SipTransport.UDP,
    val password: String = "",
) {
    val isComplete: Boolean get() = username.isNotEmpty() && domain.isNotEmpty()

    /** The domain without its port. */
    val host: String get() = domain.substringBefore(':')

    /** As typed, without spaces around the user name and server, which a pasted value often brings. */
    fun trimmed() = copy(username = username.trim(), domain = domain.trim())
}

/**
 * Saves the account: the user name, server and transport in the app's preferences, the password encrypted
 * with a key that stays in the phone's Android Keystore. Nothing of it is backed up (see the manifest).
 */
class AccountStore(context: Context) {
    private val prefs = context.getSharedPreferences("account", Context.MODE_PRIVATE)

    fun load(): AccountSettings = AccountSettings(
        username = prefs.getString("username", "") ?: "",
        domain = prefs.getString("domain", "") ?: "",
        transport = if (prefs.getString("transport", "") == "TCP") SipTransport.TCP else SipTransport.UDP,
        password = prefs.getString("password", null)?.let(PasswordVault::decrypt) ?: "",
    )

    fun save(settings: AccountSettings) {
        prefs.edit()
            .putString("username", settings.username)
            .putString("domain", settings.domain)
            .putString("transport", settings.transport.name)
            .putString("password", PasswordVault.encrypt(settings.password))
            .apply()
    }
}

/** AES-GCM with a key generated in, and never leaving, the Android Keystore. Usable once the phone was unlocked after a restart. */
private object PasswordVault {
    private const val ALIAS = "sip.password"
    private const val TRANSFORMATION = "AES/GCM/NoPadding"

    private fun key(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(ALIAS, null) as? SecretKey)?.let { return it }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        generator.init(
            KeyGenParameterSpec.Builder(ALIAS, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        return generator.generateKey()
    }

    fun encrypt(password: String): String? {
        if (password.isEmpty()) return null
        return try {
            val cipher = Cipher.getInstance(TRANSFORMATION).apply { init(Cipher.ENCRYPT_MODE, key()) }
            val sealed = cipher.iv + cipher.doFinal(password.toByteArray(Charsets.UTF_8))
            Base64.encodeToString(sealed, Base64.NO_WRAP)
        } catch (e: Exception) {
            AppLog.log("SipPhone: couldn't encrypt the password: $e")
            null
        }
    }

    fun decrypt(text: String): String? = try {
        val sealed = Base64.decode(text, Base64.NO_WRAP)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, sealed, 0, 12))
        String(cipher.doFinal(sealed, 12, sealed.size - 12), Charsets.UTF_8)
    } catch (e: Exception) {
        AppLog.log("SipPhone: couldn't read the saved password: $e")
        null
    }
}
