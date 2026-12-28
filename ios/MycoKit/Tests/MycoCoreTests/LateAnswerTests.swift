import Foundation
import Testing
import MycoAPI
@testable import MycoCore

/// A question nothing waits on any more, or asked on the agent's own
/// wakeup: a choice of it goes as a new message that says what it answers
/// (the desktop app's rule).
struct LateAnswerTests {
    let me = "@console:alice"
    let t0 = Date(timeIntervalSince1970: 1_800_000_000)

    func msg(_ id: String, from: String, to: String, type: String = "task", body: String = "", status: String = "done",
             replyTo: String? = nil, thread: String? = nil, at: TimeInterval) -> Message {
        Message(id: id, from: from, to: to, threadId: thread, replyTo: replyTo, type: type, body: body, status: status,
                createdAt: t0.addingTimeInterval(at))
    }

    func ask(_ id: String, on task: String, to: String, body: String = "用哪个？\n1. 甲\n2. 乙", at: TimeInterval) -> Message {
        var m = msg(id, from: "coder", to: to, type: "progress", body: body, replyTo: task, thread: task, at: at)
        m.ask = true
        return m
    }

    @Test func whichQuestionsGoAsANewMessage() {
        var mine = msg("t1", from: me, to: "coder", status: "done", at: 0)
        mine.asking = nil
        var waiting = msg("t2", from: me, to: "coder", status: "held", at: 10)
        waiting.asking = "q2"
        var wake = msg("w1", from: "coder", to: "coder", status: "held", at: 20)
        wake.automation = "auto_1"
        wake.asking = "q3"
        let other = msg("t4", from: "lead", to: "coder", status: "done", at: 30)
        var native = ask("q5", on: "t1", to: me, body: "Approve this native operation once?\n1. Yes\n2. No", at: 6)
        native.ask = true
        let messages = [
            mine, ask("q1", on: "t1", to: me, at: 5), native,
            waiting, ask("q2", on: "t2", to: me, at: 11),
            wake, ask("q3", on: "w1", to: "coder", at: 21),
            other, ask("q4", on: "t4", to: "lead", at: 31),
            ask("q6", on: "gone", to: me, at: 40),
        ]
        let open = ConversationBuilder.openQuestions(me: me, messages: messages)
        #expect(open == ["q2": "t2"])
        let late = ConversationBuilder.lateQuestions(me: me, agent: "coder", messages: messages, open: open)
        // Mine that nothing waits on, its own wakeup's (still waiting: not
        // "no longer"), one to me whose task is not here. Not the one that
        // waits (answered in place), not another's, not a command's permission.
        #expect(late == ["q1": true, "q3": false, "q6": true])
    }

    @Test func oneAnsweredInPlaceIsNotAskedAgain() {
        let task = msg("t1", from: me, to: "coder", status: "done", at: 0)
        var answer = msg("s1", from: me, to: "coder", type: "steer", body: "甲", replyTo: "t1", at: 6)
        answer.answers = "q1"
        let messages = [task, ask("q1", on: "t1", to: me, at: 5), answer, ask("q2", on: "t1", to: me, at: 8)]
        let late = ConversationBuilder.lateQuestions(me: me, agent: "coder", messages: messages, open: [:])
        #expect(late == ["q2": true])
        // (a hub before `answers`: mine on its task before the next question)
        var older = answer
        older.answers = nil
        #expect(ConversationBuilder.lateQuestions(me: me, agent: "coder", messages: [task, messages[1], older, messages[3]], open: [:]) == ["q2": true])
    }

    @Test func aChoiceSentLateIsFoundAgainForItsOwnQuestion() {
        AppLanguage.$forced.withValue(.zh) {
            let q1 = ask("q1", on: "t1", to: me, at: 5)
            let body = ConversationBuilder.lateAnswerBody(choice: "乙", quoted: "用哪个？")
            #expect(body == "乙\n\n> 回答你之前问的：用哪个？")
            let sent = msg("n1", from: me, to: "coder", body: body, status: "queued", thread: "t1", at: 9)
            #expect(ConversationBuilder.lateAnswer(to: q1, quoted: "用哪个？", labels: ["甲", "乙"], among: [q1, sent])?.choice == "乙")
            // Not one sent before it, nor one that is not a choice of it.
            let before = msg("n0", from: me, to: "coder", body: body, at: 1)
            let free = msg("n2", from: me, to: "coder", body: ConversationBuilder.lateAnswerBody(choice: "丙", quoted: "用哪个？"), at: 9)
            #expect(ConversationBuilder.lateAnswer(to: q1, quoted: "用哪个？", labels: ["甲", "乙"], among: [q1, before, free]) == nil)
            // The same words asked twice: the answer in the other's thread is the other's.
            let q2 = ask("q2", on: "t2", to: me, at: 6)
            let other = msg("n3", from: me, to: "coder", body: body, thread: "t2", at: 9)
            #expect(ConversationBuilder.lateAnswer(to: q1, quoted: "用哪个？", labels: ["甲", "乙"], among: [q1, q2, other]) == nil)
            #expect(ConversationBuilder.lateAnswer(to: q2, quoted: "用哪个？", labels: ["甲", "乙"], among: [q1, q2, other])?.choice == "乙")
        }
    }
}
