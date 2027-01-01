package com.royhoshen2023.sipphone

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import com.royhoshen2023.sipphone.notify.MissedCalls
import com.royhoshen2023.sipphone.sip.SipManager
import com.royhoshen2023.sipphone.ui.MainScreen
import com.royhoshen2023.sipphone.ui.SipPhoneTheme

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        // Only the first time: after a rotation the same link would ask again.
        if (savedInstanceState == null) {
            openLink(intent)
            openNotification(intent)
        }
        setContent { SipPhoneTheme { MainScreen() } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        openLink(intent)
        openNotification(intent)
    }

    /** A tapped missed-call notification: open Recents, or call back. */
    private fun openNotification(intent: Intent?) {
        intent ?: return
        intent.getStringExtra(MissedCalls.EXTRA_CALL_BACK)?.let { number ->
            MissedCalls.cancel(this, intent.getIntExtra(MissedCalls.EXTRA_NOTIFICATION_ID, 0))
            SipManager.dialWhenRegistered(number)
            return
        }
        if (intent.getBooleanExtra(MissedCalls.EXTRA_OPEN_RECENTS, false)) AppNavigation.show(AppTab.RECENTS)
    }

    /** A setup link: https://www.simplesipphone.app/setup/#… or simplesipphone://setup#… */
    private fun openLink(intent: Intent?) {
        if (intent?.action == Intent.ACTION_VIEW) intent.dataString?.let { SipManager.openSetupLink(it) }
    }
}
