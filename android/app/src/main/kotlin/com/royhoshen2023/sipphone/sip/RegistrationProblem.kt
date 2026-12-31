package com.royhoshen2023.sipphone.sip

import android.content.Context
import java.security.MessageDigest

/** Why registering failed, when the PBX's one-word answer needs explaining (the iPhone app's RegistrationProblem.swift). */
enum class RegistrationProblem {
    /**
     * 403 before any password challenge: the PBX refuses this phone's network address (MikoPBX's
     * intrusion protection, i.e. fail2ban, or a network filter), so a new password won't help.
     */
    REFUSED_NETWORK,

    /** 401/407: the PBX rejected the extension or password, and the app stopped trying (see RejectedPassword). */
    WRONG_PASSWORD;

    /** Shown under the status on the Account tab. */
    val advice: String
        get() = when (this) {
            REFUSED_NETWORK ->
                "The PBX refuses this phone's network address, before it even checks the password. " +
                    "This usually means its intrusion protection blocked the address after failed sign-ins, or the " +
                    "extension only accepts some networks. Ask your administrator to unblock it (in MikoPBX: Network " +
                    "and Firewall → Intrusion protection) or to allow your network, then tap Save & register."
            WRONG_PASSWORD ->
                "The PBX rejected the extension or SIP password. The app stopped trying, because repeated " +
                    "failed sign-ins make the PBX's intrusion protection block this phone. Check both with your " +
                    "administrator, or open a new setup link from them, then tap Save & register."
        }

    /** Shown small on the keypad, under the status. */
    val keypadNote: String
        get() = when (this) {
            REFUSED_NETWORK -> "The PBX refuses this network. See the Account tab."
            WRONG_PASSWORD -> "The app stopped trying. See the Account tab."
        }
}

/**
 * The account whose password the PBX rejected, kept so the app doesn't try it again by itself: not when it
 * opens or restarts, not for a push (each try counts towards a ban). Only a hash is stored. Tapping
 * Save & register, or a setup link, tries again.
 */
class RejectedPassword(context: Context) {
    private val prefs = context.getSharedPreferences("registration", Context.MODE_PRIVATE)

    fun remember(settings: AccountSettings) = prefs.edit().putString(KEY, fingerprint(settings)).apply()

    fun forget() = prefs.edit().remove(KEY).apply()

    /** Whether these are the credentials the PBX rejected. */
    fun matches(settings: AccountSettings): Boolean = prefs.getString(KEY, null) == fingerprint(settings)

    companion object {
        private const val KEY = "sip.rejectedPassword"

        /** The same text and hash as the iPhone app. */
        fun fingerprint(s: AccountSettings): String {
            val text = "${s.username.lowercase()}\n${s.domain.lowercase()}\n${s.password}"
            return MessageDigest.getInstance("SHA-256").digest(text.toByteArray(Charsets.UTF_8))
                .joinToString("") { "%02x".format(it) }
        }
    }
}
