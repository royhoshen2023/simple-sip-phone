package com.royhoshen2023.sipphone.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.royhoshen2023.sipphone.sip.AccountSettings
import com.royhoshen2023.sipphone.sip.SetupLink
import com.royhoshen2023.sipphone.sip.SipManager

/** Asks the user to confirm a setup link from the PBX administrator before the app signs in with it. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SetupSheet(link: SetupLink, current: AccountSettings, onSetUp: () -> Unit) {
    // The saved account this link would replace, if it's another one.
    val replaced = current.takeIf {
        it.isComplete && !(it.username == link.username && it.domain.lowercase() == link.server)
    }?.let { "${it.username}@${it.domain}" }

    ModalBottomSheet(onDismissRequest = { SipManager.dismissSetup() }) {
        SetupDetails(link, replaced, onSetUp)
    }
}

@Composable
fun SetupDetails(link: SetupLink, replaced: String?, onSetUp: () -> Unit) {
        Column(Modifier.padding(horizontal = 24.dp).navigationBarsPadding(), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text("Set up Simple Sip Phone", style = MaterialTheme.typography.titleLarge)
            Text("From your PBX administrator", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
            Detail("Extension", if (link.name.isEmpty()) link.username else "${link.username} · ${link.name}")
            Detail("Server", link.server)
            Detail("Transport", link.transport.label)
            Detail("Password", if (link.password.isEmpty()) "Not in the link" else "Included")
            replaced?.let { Note("This replaces your current account, $it.") }
            Note(
                if (link.password.isEmpty()) "Type the password your administrator gave you in the Account tab, then tap Save & register."
                else "Once you're set up, you can delete the message with the link: it contains your password."
            )
            Button(
                onClick = {
                    SipManager.applySetup(link)
                    onSetUp()
                },
                modifier = Modifier.fillMaxWidth(),
            ) { Text(if (link.password.isEmpty()) "Continue" else "Set up", fontWeight = FontWeight.Bold) }
            TextButton(onClick = { SipManager.dismissSetup() }, modifier = Modifier.fillMaxWidth().padding(bottom = 16.dp)) {
                Text("Cancel")
            }
        }
}

@Composable
private fun Detail(label: String, value: String) {
    Row(Modifier.fillMaxWidth()) {
        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        Text(value, style = MaterialTheme.typography.bodyLarge, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.End)
    }
    HorizontalDivider()
}

@Composable
private fun Note(text: String) {
    Text(text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
}
