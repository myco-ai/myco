import Foundation
import MycoCore

/// What a widget shows before it has read anything (the system's
/// placeholder and its widget gallery): made-up names, no real data.
public enum WidgetSamples {
    public static func preview(now: Date = Date()) -> WidgetSnapshot {
        WidgetSnapshot(
            workspace: "", workspaceName: "myco", at: now,
            waiting: WidgetSnapshot.Waiting(count: 2, items: [
                WidgetSnapshot.Wait(id: "q1", kind: "question", agent: "frontend", agentName: L("前端工程师", "Frontend"), project: "app",
                                    taskId: "t1", since: now.addingTimeInterval(-7 * 60), summary: L("导航栏放底部还是顶部？", "Tab bar at the top or the bottom?")),
                WidgetSnapshot.Wait(id: "q2", kind: "approval", agent: "backend", agentName: L("后端工程师", "Backend"), project: "app",
                                    taskId: "t2", since: now.addingTimeInterval(-25 * 60), summary: L("等你批准", "Needs your approval")),
            ]),
            working: [
                WidgetSnapshot.Worker(name: "backend", displayName: L("后端工程师", "Backend"), line: L("在改推送接口的测试", "Fixing the push tests")),
                WidgetSnapshot.Worker(name: "ops", displayName: L("运维", "Ops"), line: L("在看 CI 日志", "Reading CI logs")),
            ],
            workingCount: 2,
            quota: [
                WidgetSnapshot.QuotaLine(id: "a", title: "Codex · " + L("后端工程师", "Backend"), window: "5h", left: 14,
                                         resetsAt: now.addingTimeInterval(55 * 60), spent: false, level: "low", observedAt: now),
                WidgetSnapshot.QuotaLine(id: "b", title: "Claude · " + L("协调者", "Lead"), window: "5h", left: 38,
                                         resetsAt: now.addingTimeInterval(160 * 60), spent: false, level: "ok", observedAt: now),
            ])
    }
}
