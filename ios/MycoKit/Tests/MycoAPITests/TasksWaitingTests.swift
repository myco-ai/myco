import Foundation
import Testing
@testable import MycoAPI

/// `GET /v1/tasks/waiting` as docs/api.md shows it.
struct TasksWaitingTests {
    @Test func theDocumentedAnswerReads() throws {
        let json = """
        {"observed_at": "2026-12-20T00:00:00Z", "project": "acme", "for": "@console:alice", "truncated": false,
         "items": [{"id": "question:msg_question", "kind": "question", "task_id": "msg_task", "thread_id": "msg_root",
           "project": "acme", "from": "@console:alice", "to": "worker", "waiting_for": "@console:alice",
           "since": "2026-12-19T23:55:00Z", "summary": "Which environment should I use?", "question_id": "msg_question",
           "agent": {"name": "worker", "display_name": "Worker", "machine_id": "mch_example",
             "binding": {"harness": "codex", "session_id": "thread_example", "environment": "WSL", "workdir": "/work/acme"}}},
          {"id": "secret:apr_1", "kind": "secret", "task_id": "msg_t2", "thread_id": "msg_t2", "project": "acme",
           "from": "@console:alice", "to": "worker", "waiting_for": "@console:alice", "since": "2026-12-19T23:58:00.123456789Z",
           "summary": "(encrypted)", "encrypted": true, "approval_id": "apr_1", "secret_id": "sec_1",
           "agent": {"name": "worker", "display_name": "", "machine_id": "", "binding": {}}},
          {"id": "broken"}]}
        """
        let waiting = try HubJSON.decoder().decode(TasksWaiting.self, from: Data(json.utf8))
        #expect(waiting.project == "acme")
        #expect(waiting.for == "@console:alice")
        #expect(waiting.items.count == 2, "an item this version cannot read is skipped")
        let first = try #require(waiting.items.first)
        #expect(first.kind == "question")
        #expect(first.taskId == "msg_task")
        #expect(first.questionId == "msg_question")
        #expect(first.agent.displayName == "Worker")
        #expect(first.agent.binding?.sessionId == "thread_example")
        #expect(waiting.items[1].encrypted == true)
        #expect(waiting.items[1].secretId == "sec_1")
    }
}
