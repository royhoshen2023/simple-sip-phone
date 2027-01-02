package com.royhoshen2023.sipphone.pbx

import android.content.Context
import androidx.core.content.edit
import com.royhoshen2023.sipphone.sip.AppLog
import com.royhoshen2023.sipphone.sip.SipManager

/** [PbxMemory] in the app's preferences (not backed up, like the rest of the app's data). */
private class PrefsPbxMemory(context: Context) : PbxMemory {
    private val prefs = context.getSharedPreferences("pbx", Context.MODE_PRIVATE)

    override var workingBase: String?
        get() = prefs.getString(WORKING_BASE, null)
        set(value) = prefs.edit { if (value == null) remove(WORKING_BASE) else putString(WORKING_BASE, value) }

    override fun certificate(base: String): String? = prefs.getString(CERTIFICATE + base, null)

    override fun rememberCertificate(base: String, pin: String) = prefs.edit { putString(CERTIFICATE + base, pin) }

    override fun forget() = prefs.edit { clear() }

    private companion object {
        const val WORKING_BASE = "workingBase"
        const val CERTIFICATE = "certificate."
    }
}

/** The app's one [PbxClient]. */
object Pbx {
    lateinit var client: PbxClient
        private set
    private lateinit var memory: PbxMemory

    fun start(context: Context) {
        memory = PrefsPbxMemory(context.applicationContext)
        PbxClient.log = AppLog::log
        client = PbxClient(memory, isRejected = SipManager::passwordWasRejected)
    }

    /** Signed out, another account, or Save & register: forget the PBX's web address and certificates. */
    fun forget() {
        if (::memory.isInitialized) memory.forget()
    }
}
