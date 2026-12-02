import Foundation
import Testing
@testable import MycoCore

/// The workspace's goal and workflow messages, exactly as the hub writes
/// them (internal/app/goals.go, workflows.go), read into their parts: the
/// desktop's web/scripts/goal-text.test.mjs and WorkflowNote.tsx.
struct SystemTextsTests {
    let instructions = "Advance this goal while respecting the owner's permissions. Before finishing this turn, run myco goal report --id gol_x --summary <summary> --progressed (or --no-progress)."

    @Test func aGoalsRoundIsRead() throws {
        // A first round: no previous summary, no next step (empty values).
        let turn = try #require(SystemTexts.goalTurn("Goal turn 1/16 · gol_x\nREAD-ONLY OBJECTIVE: 看看进度，跟进到上线\nDONE WHEN: 第一版上线\nDeadline: 2026-11-29T13:38:14Z\nPrevious summary: \nNext step: \n\(instructions)"))
        #expect(turn.round == 1)
        #expect(turn.max == 16)
        #expect(turn.id == "gol_x")
        #expect(turn.objective == "看看进度，跟进到上线")
        #expect(turn.doneWhen == "第一版上线")
        #expect(turn.deadline == ISO8601DateFormatter().date(from: "2026-11-29T13:38:14Z"))
        #expect(turn.previous == "")
        #expect(turn.next == "")
        #expect(turn.rest.hasPrefix("Advance this goal"))
        #expect(SystemTexts.goalTurn("Goal turn soon") == nil)
    }

    @Test func howAGoalEndedIsRead() throws {
        // Stopped with nothing next and no reason: it ends in "Reason: ",
        // whose space the trimming takes.
        let stopped = try #require(SystemTexts.goalNote("Goal gol_x: stopped\nObjective: 看看进度\nRounds: 1/16\nProgress: 代码已在 main；上线卡在令牌授权。\nNext step: \nReason: "))
        #expect(stopped.state == "stopped")
        #expect(stopped.round == 1)
        #expect(stopped.progress == "代码已在 main；上线卡在令牌授权。")
        #expect(stopped.next == "")
        #expect(stopped.reason == "")
        #expect(SystemTexts.goalOutcome(stopped) == L("目标停止了", "Goal stopped"))
        // Achieved, with a reason; progress over two lines.
        let done = try #require(SystemTexts.goalNote("Goal gol_y: achieved\nObjective: 改成能重入\nRounds: 4/16\nProgress: 加了锁文件\n和测试\nNext step: \nReason: 第 4 轮：重复启动只会留一个进程"))
        #expect(done.state == "achieved")
        #expect(done.progress == "加了锁文件\n和测试")
        #expect(done.reason == "第 4 轮：重复启动只会留一个进程")
        // Paused: what it waits on, and the line asking me to decide.
        let paused = try #require(SystemTexts.goalNote("Goal gol_z: paused\nObjective: 让 CI 跑通\nRounds: 4/16\nProgress: 排不到构建机\nNext step: 换一台\nReason: blocked or four rounds without progress\nWaiting: agent busy: 2 open tasks\n请决定下一步怎么做，确认后再恢复目标。 / Please decide how to continue; resume the goal after your decision."))
        #expect(paused.state == "paused")
        #expect(paused.waiting == "agent busy: 2 open tasks")
        #expect(paused.next == "换一台")
        #expect(SystemTexts.goalOutcomeWords(paused.reason) == L("卡住了，或连续 4 轮没有进展", "Blocked, or four rounds without progress"))
        #expect(SystemTexts.goalWaitingWords(paused.waiting) == L("正忙于 2 项任务", "Busy with 2 tasks"))
        #expect(SystemTexts.goalWaitingWords("ordinary tasks queued: 3") == L("先处理 3 项排队任务", "3 queued tasks go first"))
        #expect(SystemTexts.goalWaitingWords("something new") == "something new")
        #expect(SystemTexts.goalNote("Goal: ship it") == nil)
    }

    @Test func aWorkflowStepIsRead() throws {
        let body = "[工作流「myco-release」· 第 6 步 finish · 第 2 次]\n\n发布 v1.2\n\n---\n这是工作流里的一步：只做这一步，不要自己安排下一步，工作流会接着走。\n做完照常 myco message reply 回复，第一行写一句话总结。\n"
        let step = try #require(SystemTexts.workflowStep(body))
        #expect(step.name == "myco-release")
        #expect(step.n == 6)
        #expect(step.label == "finish")
        #expect(step.attempt == 2)
        #expect(step.prompt == "发布 v1.2")
        #expect(step.rest.hasPrefix("这是工作流里的一步"))
        #expect(SystemTexts.workflowHead(step) == L("工作流 · myco-release · 第 6 步 finish · 第 2 次", "Workflow · myco-release · step 6, finish · try 2"))
        // The first try says no try.
        let first = try #require(SystemTexts.workflowStep("[工作流「写-审-改」· 第 1 步 写]\n\n加一个导出按钮"))
        #expect(first.attempt == 1)
        #expect(first.rest == "")
        #expect(SystemTexts.workflowStep("[工作流] 不是") == nil)
    }

    @Test func aWorkflowsEndIsRead() throws {
        let body = "[工作流「myco-release」失败了：test 超时]\n运行 run_abc\n- select（wsl-shell）：退出码 0\n- test（mac-exec）：超时了\n多一行\n详情：myco workflow run show --id run_abc"
        let note = try #require(SystemTexts.workflowNote(body))
        #expect(note.name == "myco-release")
        #expect(note.status == .failed)
        #expect(note.why == "test 超时")
        #expect(note.runID == "run_abc")
        #expect(note.steps.map(\.label) == ["select", "test"])
        #expect(note.steps.map(\.target) == ["wsl-shell", "mac-exec"])
        #expect(note.steps[1].line == "超时了\n多一行")
        #expect(note.steps.map(\.bad) == [false, true])
        // Its run on the same line as the head reads the same.
        let oneLine = try #require(SystemTexts.workflowNote("[工作流「写-审-改」完成了] 运行 run_x\n详情：myco workflow run show --id run_x"))
        #expect(oneLine.status == .succeeded)
        #expect(oneLine.runID == "run_x")
        #expect(oneLine.steps.isEmpty)
        #expect(SystemTexts.workflowNote("[工作流「写-审-改」完成了]\n没有运行") == nil)
    }
}
