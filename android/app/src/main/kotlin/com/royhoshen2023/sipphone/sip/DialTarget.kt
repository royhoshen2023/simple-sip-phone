package com.royhoshen2023.sipphone.sip

/**
 * The SIP address to call for what was typed: a number or extension through the registrar, or a full SIP
 * address or IP address (e.g. `sip:100@192.168.1.50` or just `192.168.1.50`) to call an IP phone directly.
 * Null when there's nothing to call. The same rules as the iPhone app's SipManager.dial.
 */
fun dialTarget(typed: String, account: AccountSettings): String? {
    val t = typed.trim()
    return when {
        t.isEmpty() -> null
        t.startsWith("sip:") || t.startsWith("sips:") -> t
        '@' in t -> "sip:$t"
        '.' in t || ':' in t -> "sip:$t"              // bare IP or host
        account.isComplete -> "sip:$t@${account.domain}"
        else -> null
    }
}
