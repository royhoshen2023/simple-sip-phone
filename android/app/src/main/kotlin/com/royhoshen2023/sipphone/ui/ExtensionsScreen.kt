package com.royhoshen2023.sipphone.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Call
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.royhoshen2023.sipphone.pbx.ExtensionPresence
import com.royhoshen2023.sipphone.pbx.PresenceState
import com.royhoshen2023.sipphone.pbx.StatusTone
import com.royhoshen2023.sipphone.pbx.WatchedExtension
import com.royhoshen2023.sipphone.ui.icons.Groups
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

/**
 * Every extension on the PBX with its live status, as the iPhone app's ExtensionsView. The list comes from
 * MikoPBX (the Simple Sip Phone module); live status comes from SIP presence. Tap the phone button to call.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ExtensionsScreen(
    presence: PresenceState,
    /** The signed-in extension, marked "You". */
    me: String,
    isRegistered: Boolean,
    hasAccount: Boolean,
    onCall: (String) -> Unit,
    /** Loads the list from the PBX: when the tab opens, then every 5 minutes while it's shown, and on pull. */
    refresh: suspend () -> Unit,
    modifier: Modifier = Modifier,
) {
    var search by rememberSaveable { mutableStateOf("") }
    val scope = rememberCoroutineScope()
    LaunchedEffect(Unit) {
        while (isActive) {
            refresh()
            delay(300_000)
        }
    }
    val q = search.trim()
    val shown = if (q.isEmpty()) presence.watched else presence.watched.filter {
        it.number.contains(q, ignoreCase = true) || it.name.contains(q, ignoreCase = true)
    }

    Column(modifier.fillMaxSize()) {
        Text("Extensions", style = MaterialTheme.typography.headlineMedium,
            modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 8.dp))
        if (presence.watched.isEmpty()) {
            EmptyExtensions(presence, hasAccount) { scope.launch { refresh() } }
            return@Column
        }
        OutlinedTextField(
            value = search,
            onValueChange = { search = it },
            placeholder = { Text("Number or name") },
            leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
            trailingIcon = {
                if (search.isNotEmpty()) IconButton(onClick = { search = "" }) { Icon(Icons.Filled.Clear, contentDescription = "Clear search") }
            },
            singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
        )
        PullToRefreshBox(
            isRefreshing = presence.isLoading,
            onRefresh = { scope.launch { refresh() } },
            modifier = Modifier.fillMaxSize(),
        ) {
            LazyColumn(Modifier.fillMaxSize()) {
                presence.directoryError?.let { error ->
                    item { Notice(error, MaterialTheme.colorScheme.error, MaterialTheme.colorScheme.error) }
                }
                if (!presence.isActive) {
                    item { Notice("Register your SIP account to see live status.", HoldOrange, MaterialTheme.colorScheme.onSurface) }
                }
                item {
                    val live = if (presence.isActive) presence.live else emptyMap()
                    Text(WatchedExtension.summary(presence.watched, live).uppercase(),
                        style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 4.dp))
                }
                items(shown, key = { it.number }) { ext ->
                    ExtensionRow(
                        ext,
                        live = if (presence.isActive) presence.live[ext.number] else null,
                        isMe = ext.number == me,
                        canCall = isRegistered && ext.number != me,
                        onCall = { onCall(ext.number) },
                    )
                    HorizontalDivider(Modifier.padding(start = 44.dp))
                }
            }
        }
    }
}

@Composable
private fun EmptyExtensions(presence: PresenceState, hasAccount: Boolean, onTryAgain: () -> Unit) {
    Box(Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
            val muted = MaterialTheme.colorScheme.onSurfaceVariant
            when {
                presence.isLoading -> {
                    CircularProgressIndicator()
                    Text("Loading extensions…", color = muted)
                }
                !presence.isActive -> {
                    Icon(Icons.Filled.Groups, contentDescription = null, Modifier.size(48.dp), tint = muted)
                    Text("Register your SIP account in the Account tab to see your PBX's extensions.",
                        color = muted, textAlign = TextAlign.Center)
                }
                else -> {
                    Icon(Icons.Filled.Groups, contentDescription = null, Modifier.size(48.dp), tint = muted)
                    Text(presence.directoryError ?: "No extensions yet.", color = muted, textAlign = TextAlign.Center)
                    Button(onClick = onTryAgain, enabled = hasAccount) { Text("Try again") }
                }
            }
        }
    }
}

@Composable
private fun Notice(text: String, iconColor: Color, textColor: Color) {
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(Icons.Filled.Warning, contentDescription = null, tint = iconColor, modifier = Modifier.size(18.dp))
        Spacer(Modifier.width(8.dp))
        Text(text, style = MaterialTheme.typography.bodySmall, color = textColor)
    }
}

@Composable
private fun ExtensionRow(ext: WatchedExtension, live: ExtensionPresence?, isMe: Boolean, canCall: Boolean, onCall: () -> Unit) {
    val status = ext.statusText(live)
    Row(
        Modifier.fillMaxWidth().alpha(if (ext.isDisabled) 0.5f else 1f).padding(start = 16.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        StatusDot(ext.tone(live), 12)
        Spacer(Modifier.width(16.dp))
        Column(
            Modifier.weight(1f).padding(vertical = 6.dp)
                .clearAndSetSemantics { contentDescription = listOf(ext.number, ext.name, if (isMe) "You" else "", status).filter { it.isNotEmpty() }.joinToString(", ") },
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(ext.number, style = MaterialTheme.typography.titleMedium.copy(fontFeatureSettings = "tnum"))
                if (ext.name.isNotEmpty()) {
                    Spacer(Modifier.width(8.dp))
                    Text(ext.name, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f, fill = false))
                }
                if (isMe) {
                    Spacer(Modifier.width(8.dp))
                    Text("You", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onPrimaryContainer,
                        modifier = Modifier.clip(RoundedCornerShape(50)).background(MaterialTheme.colorScheme.primaryContainer)
                            .padding(horizontal = 6.dp, vertical = 1.dp))
                }
            }
            Text(status, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (canCall && !ext.isDisabled) {
            IconButton(onClick = onCall) { Icon(Icons.Filled.Call, contentDescription = "Call ${ext.number}", tint = CallGreen) }
        } else {
            Spacer(Modifier.size(48.dp))
        }
    }
}

/** The status dot's colour, on the Extensions tab, the Keypad and in the car (as on the iPhone). */
fun StatusTone.color(): Color = when (this) {
    StatusTone.FREE -> CallGreen
    StatusTone.RINGING -> HoldOrange
    StatusTone.BUSY -> CallRed
    StatusTone.OFFLINE -> Color.Gray
    StatusTone.PROBLEM -> ProblemYellow
    StatusTone.DO_NOT_DISTURB -> DndPurple
    StatusTone.UNKNOWN, StatusTone.DISABLED -> Color.Gray.copy(alpha = 0.4f)
}

@Composable
fun StatusDot(tone: StatusTone, size: Int) {
    Box(Modifier.size(size.dp).clip(CircleShape).background(tone.color()))
}
