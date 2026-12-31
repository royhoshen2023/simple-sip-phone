package com.royhoshen2023.sipphone

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.royhoshen2023.sipphone.sip.CallPhase
import com.royhoshen2023.sipphone.sip.SipManager
import com.royhoshen2023.sipphone.ui.CallScreen
import com.royhoshen2023.sipphone.ui.SipPhoneTheme

/**
 * The call screen on its own, over the lock screen: opened by the ringing call's full-screen
 * notification, by tapping the call notification, or by its Answer button.
 */
class CallActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        setShowWhenLocked(true)
        setTurnScreenOn(true)
        if (savedInstanceState == null) act(intent)
        setContent {
            SipPhoneTheme {
                val state by SipManager.state.collectAsStateWithLifecycle()
                LaunchedEffect(state.phase) { if (state.phase == CallPhase.IDLE) finish() }
                CallScreen(state)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        act(intent)
    }

    private fun act(intent: Intent?) {
        if (intent?.action == ACTION_ANSWER) SipManager.answer()
    }

    companion object {
        const val ACTION_ANSWER = "com.royhoshen2023.sipphone.ANSWER"
    }
}
