package com.royhoshen2023.sipphone.push

/**
 * What the app's REGISTER tells the PBX about pushes (RFC 8599 Contact parameters), as the iPhone app's
 * SipManager.pushContactParameters does with its Apple token. The MikoPBX module (1.13.0+) reads them
 * and wakes the app with a Firebase push through the relay when the extension is called.
 */
object PushRegistration {
    /** With a push token: 7 days, so the PBX keeps the extension online while the app is closed. */
    const val SLEEPING = 7 * 24 * 3600
    /** Without one the app can't be woken: an hour, as linphone does by default. */
    const val AWAKE = 3600

    /** The pattern the module and the relay accept for FCM tokens (they contain ':' and keep their case). */
    private val TOKEN = Regex("^[A-Za-z0-9_:-]{32,1000}$")
    private val PROJECT = Regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$")

    fun isUsable(token: String?, project: String) = token != null && TOKEN.matches(token) && PROJECT.matches(project)

    /** e.g. pn-provider=fcm;pn-prid=<FCM token>;pn-param=<Firebase project id>, or "" without a usable token. */
    fun contactParameters(token: String?, project: String): String =
        if (isUsable(token, project)) "pn-provider=fcm;pn-prid=$token;pn-param=$project" else ""

    fun expires(token: String?, project: String) = if (isUsable(token, project)) SLEEPING else AWAKE
}
