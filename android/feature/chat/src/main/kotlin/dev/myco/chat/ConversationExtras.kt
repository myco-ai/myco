package dev.myco.chat

import androidx.compose.foundation.*
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.myco.conversation.*
import dev.myco.model.*
import dev.myco.ui.appLanguage
import dev.myco.ui.words

private fun displayTime(value: String, language: String): String = runCatching {
    java.time.format.DateTimeFormatter.ofLocalizedDateTime(
            java.time.format.FormatStyle.MEDIUM,
            java.time.format.FormatStyle.SHORT,
        )
        .withLocale(java.util.Locale.forLanguageTag(language))
        .withZone(java.time.ZoneId.systemDefault())
        .format(java.time.Instant.parse(value))
}
    .getOrDefault(value)

@Composable
internal fun SystemMessageCard(
    card: SystemMessage,
    original: String,
    openLink: (String) -> Boolean,
) {
    var expanded by remember(original) { mutableStateOf(false) }
    val goal = card.kind in setOf(SystemMessage.Kind.GoalTurn, SystemMessage.Kind.GoalNote)
    val heading =
        when (card.kind) {
            SystemMessage.Kind.Wake -> words("定时唤醒", "Wakeup") + " · " + card.name
            SystemMessage.Kind.Automation -> words("自动化", "Automation") + " · " + card.name
            else -> if (goal) words("目标", "Goal") else words("工作流", "Workflow") + " · " + card.name
        }
    val language = appLanguage()
    val outcome =
        when (card.state) {
            "achieved" -> words("目标达成", "Goal achieved")
            "paused" -> words("目标暂停，等你决定", "Goal paused, waiting for you")
            "abandoned" -> words("目标已放弃", "Goal given up")
            "expired" -> words("目标已到期", "Goal out of time")
            "stopped" -> words("目标已停止", "Goal stopped")
            "blocked" -> words("目标遇到阻碍", "Goal blocked")
            "succeeded" -> words("已完成", "Completed")
            "failed" -> words("失败了", "Failed")
            "cancelled" -> words("已取消", "Cancelled")
            "schedule" -> words("到点", "On schedule")
            "manual" -> words("手动", "By hand")
            "condition matched" -> words("条件满足", "Condition met")
            else -> card.state
        }
    Surface(
        color = MaterialTheme.colorScheme.surfaceContainer,
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier.fillMaxWidth().testTag("system_${card.kind}"),
    ) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(
                heading,
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (card.round > 0)
                Text(
                    if (goal)
                        words(
                            "第 ${card.round}/${card.limit} 轮",
                            "Round ${card.round} of ${card.limit}",
                        )
                    else words("第 ${card.round} 步 · $outcome", "Step ${card.round} · $outcome"),
                    style = MaterialTheme.typography.bodySmall,
                )
            if (card.kind != SystemMessage.Kind.WorkflowStep && outcome.isNotBlank())
                Text(outcome, style = MaterialTheme.typography.titleSmall)
            if (card.unchanged)
                Text(
                    words("内容同上次", "Content unchanged"),
                    style = MaterialTheme.typography.bodySmall,
                )
            if (card.summary.isNotBlank()) Markdown(card.summary, openLink = openLink)
            card.facts
                .filter { it.second.isNotBlank() }
                .forEach { (key, value) ->
                    Text(
                        when (key) {
                            "Coordinator" -> words("设置人", key)
                            "Project" -> words("项目", key)
                            "Triggered at" -> words("触发于", key)
                            "Trigger number" -> words("触发次数", key)
                            "Next" -> words("下次唤醒", key)
                            "Last check" -> words("上次检查", key)
                            "Done when" -> words("完成标准", key)
                            "Deadline" -> words("截止时间", key)
                            "Last round" -> words("上一轮", key)
                            "Next step" -> words("下一步", key)
                            "Progress" -> words("进展", key)
                            "Why" -> words("原因", key)
                            "Waiting" -> words("在等", key)
                            "Run" -> words("运行", key)
                            else -> key
                        },
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Text(
                        if (key in setOf("Deadline", "Triggered at", "Next"))
                            displayTime(value.trim(), language)
                        else
                            when (value.trim()) {
                                "blocked or four rounds without progress" ->
                                    words(
                                        "遇到阻碍，或连续四轮没有进展",
                                        "Blocked, or four rounds without progress",
                                    )
                                "round_limit" -> words("轮次已用完", "Out of rounds")
                                "deadline reached" -> words("已到截止时间", "The deadline passed")
                                "target agent removed" ->
                                    words("会话已被移除", "The conversation was removed")
                                "target left the project" ->
                                    words("会话已离开项目", "The conversation left the project")
                                else -> value.trim()
                            },
                        style = MaterialTheme.typography.bodyMedium,
                    )
                }
            TextButton(onClick = { expanded = !expanded }, contentPadding = PaddingValues(0.dp)) {
                Text(
                    if (expanded) words("收起原文", "Hide original") else words("查看原文", "Show original")
                )
            }
            if (expanded)
                Text(
                    original,
                    style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.testTag("system_original"),
                )
        }
    }
}

@Composable
internal fun PinnedPlan(plan: ChatPlan, close: () -> Unit) {
    var expanded by remember(plan.id) { mutableStateOf(false) }
    Surface(
        color = MaterialTheme.colorScheme.surfaceContainer,
        modifier = Modifier.fillMaxWidth().testTag("pinned_plan"),
    ) {
        Row(Modifier.padding(horizontal = 16.dp), verticalAlignment = Alignment.CenterVertically) {
            TextButton(onClick = { expanded = true }, modifier = Modifier.weight(1f)) {
                val done = plan.items.count { it.state == "done" }
                Text(
                    words(
                        "计划 · $done/${plan.items.size} 完成",
                        "Plan · $done of ${plan.items.size} done",
                    )
                )
            }
            IconButton(onClick = close) {
                Icon(Icons.Outlined.Close, words("关闭固定计划", "Close pinned plan"))
            }
        }
    }
    if (expanded)
        AlertDialog(
            onDismissRequest = { expanded = false },
            title = { Text(words("计划", "Plan")) },
            text = {
                Column(Modifier.heightIn(max = 320.dp).verticalScroll(rememberScrollState())) {
                    plan.items.forEach { item ->
                        Row(Modifier.padding(bottom = 12.dp)) {
                            Text(
                                when (item.state) {
                                    "done" -> "✓"
                                    "doing" -> "◉"
                                    else -> "○"
                                },
                                Modifier.padding(end = 10.dp),
                            )
                            Text(item.text, style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { expanded = false }) { Text(words("好", "Done")) }
            },
        )
}

@Composable
internal fun QuestionBar(question: ChatQuestion, compact: Boolean, choose: (String) -> Unit) {
    var expanded by remember(question.update.id) { mutableStateOf(false) }
    Surface(
        color = MaterialTheme.colorScheme.secondaryContainer,
        modifier = Modifier.fillMaxWidth().testTag("question_bar"),
    ) {
        Column(Modifier.padding(horizontal = 16.dp, vertical = if (compact) 0.dp else 8.dp)) {
            if (compact)
                TextButton(onClick = { expanded = true }) {
                    Text(words("在等你回答 · 查看问题", "Waiting for your answer · View question"))
                }
            else {
                Text(
                    words("在等你回答", "Waiting for your answer"),
                    style = MaterialTheme.typography.labelMedium,
                )
                Text(
                    question.update.readableBody,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.bodySmall,
                )
                Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())) {
                    TextButton(onClick = { expanded = true }) {
                        Text(words("问题详情", "Question details"))
                    }
                    question.choices.forEach { (number, _) ->
                        TextButton(onClick = { choose(number) }) {
                            Text(words("选 $number", "Option $number"))
                        }
                    }
                }
                Text(
                    words(
                        "选项会填入草稿，确认后再发送；也可以直接输入。",
                        "Options fill the draft. Review and send, or type your answer.",
                    ),
                    style = MaterialTheme.typography.labelSmall,
                )
            }
        }
    }
    if (expanded)
        AlertDialog(
            onDismissRequest = { expanded = false },
            title = { Text(words("在等你回答", "Waiting for your answer")) },
            text = {
                Column(Modifier.heightIn(max = 320.dp).verticalScroll(rememberScrollState())) {
                    Text(question.update.readableBody)
                    question.choices.forEach { (number, text) ->
                        TextButton(
                            onClick = {
                                choose(number)
                                expanded = false
                            }
                        ) {
                            Text("$number. $text")
                        }
                    }
                    Text(
                        words(
                            "选项会填入草稿，确认后再发送。",
                            "Options fill the draft. Review and send yourself.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = { expanded = false }) { Text(words("关闭", "Close")) }
            },
        )
}

@Composable
internal fun UsageBar(quota: Quota, now: Long) {
    val summary = QuotaRules.summarize(quota, now) ?: return
    var details by remember { mutableStateOf(false) }
    val language = appLanguage()
    val duration = summary.window.durationSec
    val label =
        if (duration != null && duration > 0)
            when {
                duration < 3600 -> "${duration / 60}min"
                duration < 172800 -> "${duration / 3600}h"
                duration < 2419200 -> "${duration / 86400}d"
                else -> words("月", "mo")
            }
        else
            summary.window.label
                ?: when (summary.window.name) {
                    "five_hour" -> "5h"
                    "seven_day",
                    "weekly" -> "7d"
                    "primary" -> words("短周期", "Short window")
                    "secondary" -> words("长周期", "Long window")
                    else -> summary.window.name
                }
    val number =
        if (summary.spent) words("用完", "out")
        else
            words("剩 ${summary.left}%", "${summary.left}% left") +
                if (summary.warning) words(" · 接近上限", " · Near limit") else ""
    val text =
        (if (summary.reference) words("参考额度", "Usage reference") else words("额度", "Usage")) +
            " · $label $number" +
            if (quota.shared) words(" · 同账号共享", " · Shared account") else ""
    TextButton(
        onClick = { details = !details },
        modifier = Modifier.fillMaxWidth().testTag("usage_bar"),
    ) {
        Text(
            text,
            style = MaterialTheme.typography.labelMedium,
            color =
                if (!summary.reference && summary.spent) MaterialTheme.colorScheme.error
                else MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
    if (details)
        AlertDialog(
            onDismissRequest = { details = false },
            title = { Text(words("额度", "Usage")) },
            text = {
                Column(
                    Modifier.heightIn(max = 320.dp)
                        .verticalScroll(rememberScrollState())
                        .testTag("usage_details")
                ) {
                    Text(
                        words(
                            "观测时间：${displayTime(quota.at.orEmpty(), language)}",
                            "Observed: ${displayTime(quota.at.orEmpty(), language)}",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                    )
                    if (quota.status !in listOf(null, "", "ok"))
                        Text(
                            when (quota.status) {
                                "auth_required" ->
                                    words(
                                        "会话所在电脑需要重新登录",
                                        "Sign in again on the conversation’s computer",
                                    )
                                "no_credentials" ->
                                    words(
                                        "会话所在电脑没有登录凭据",
                                        "No credentials on the conversation’s computer",
                                    )
                                else ->
                                    words(
                                        "本机额度读取尚未成功",
                                        "Usage could not be confirmed on this computer",
                                    )
                            },
                            style = MaterialTheme.typography.bodySmall,
                        )
                    if (summary.reference)
                        Text(
                            words(
                                "观测已过期或本机认证待处理，不代表当前可用。",
                                "Old observation or local authentication needs attention; this is not current availability.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                        )
                    summary.window.resetsAt?.let {
                        Text(
                            words(
                                "重置时间：${displayTime(it, language)}",
                                "Resets: ${displayTime(it, language)}",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                        )
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { details = false }) { Text(words("关闭", "Close")) }
            },
        )
}
