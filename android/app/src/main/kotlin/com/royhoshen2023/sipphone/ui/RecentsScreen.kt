package com.royhoshen2023.sipphone.ui

import com.royhoshen2023.sipphone.pbx.Presence
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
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
import androidx.compose.material.icons.Icons
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.royhoshen2023.sipphone.history.CallRecord
import com.royhoshen2023.sipphone.ui.icons.CallMade
import com.royhoshen2023.sipphone.ui.icons.CallMissed
import com.royhoshen2023.sipphone.ui.icons.CallReceived
import com.royhoshen2023.sipphone.ui.icons.History

/**
 * Recent calls, as the iPhone app's RecentsView: all or only missed ones; tap a call to call back,
 * long-press it to delete it.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun RecentsScreen(
    records: List<CallRecord>,
    canCall: Boolean,
    onCall: (String) -> Unit,
    onDelete: (String) -> Unit,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    var missedOnly by rememberSaveable { mutableStateOf(false) }
    var confirmClear by remember { mutableStateOf(false) }
    val shown = if (missedOnly) records.filter { it.isMissed } else records

    Column(modifier.fillMaxSize()) {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 16.dp), verticalAlignment = Alignment.CenterVertically) {
            Text("Recents", style = MaterialTheme.typography.headlineMedium, modifier = Modifier.weight(1f))
            TextButton(onClick = { confirmClear = true }, enabled = records.isNotEmpty()) { Text("Clear") }
        }
        SingleChoiceSegmentedButtonRow(Modifier.padding(horizontal = 16.dp, vertical = 8.dp).width(240.dp)) {
            listOf(false to "All", true to "Missed").forEachIndexed { index, (value, label) ->
                SegmentedButton(
                    selected = missedOnly == value,
                    onClick = { missedOnly = value },
                    shape = SegmentedButtonDefaults.itemShape(index, 2),
                ) { Text(label) }
            }
        }
        if (shown.isEmpty()) {
            Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Icon(Icons.Filled.History, contentDescription = null, Modifier.size(48.dp),
                        tint = MaterialTheme.colorScheme.onSurfaceVariant)
                    Text(if (missedOnly) "No missed calls" else "No recent calls", color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        } else {
            LazyColumn(Modifier.fillMaxSize()) {
                items(shown, key = { it.id }) { record ->
                    RecentRow(record, canCall, onCall = { onCall(record.number) }, onDelete = { onDelete(record.id) })
                    HorizontalDivider(Modifier.padding(start = 56.dp))
                }
            }
        }
    }

    if (confirmClear) {
        AlertDialog(
            onDismissRequest = { confirmClear = false },
            title = { Text("Clear all recent calls?") },
            confirmButton = {
                TextButton(onClick = { confirmClear = false; onClear() }) {
                    Text("Clear all", color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = { TextButton(onClick = { confirmClear = false }) { Text("Cancel") } },
        )
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun RecentRow(record: CallRecord, canCall: Boolean, onCall: () -> Unit, onDelete: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val missedColor = MaterialTheme.colorScheme.error
    val name = record.displayName(Presence::name)
    Box {
        Row(
            Modifier
                .fillMaxWidth()
                .combinedClickable(
                    // Calling back needs the registration; deleting doesn't.
                    onClickLabel = if (canCall) "Call back" else null,
                    onClick = { if (canCall) onCall() },
                    onLongClickLabel = "Delete",
                    onLongClick = { menu = true },
                )
                .padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(
                when {
                    record.isMissed -> Icons.AutoMirrored.Filled.CallMissed
                    record.direction == CallRecord.Direction.INCOMING -> Icons.AutoMirrored.Filled.CallReceived
                    else -> Icons.AutoMirrored.Filled.CallMade
                },
                contentDescription = if (record.direction == CallRecord.Direction.INCOMING) "Incoming" else "Outgoing",
                tint = if (record.isMissed) missedColor else MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.size(22.dp),
            )
            Spacer(Modifier.width(18.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    name.ifEmpty { record.number },
                    style = MaterialTheme.typography.titleMedium,
                    color = if (record.isMissed) missedColor else MaterialTheme.colorScheme.onSurface,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                Text(record.detailText(name), style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Text(record.whenText(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            DropdownMenuItem(text = { Text("Delete") }, onClick = { menu = false; onDelete() })
        }
    }
}
