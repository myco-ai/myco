import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

/// A new conversation written before it exists: where it runs is picked
/// already, and the first message starts it.
@MainActor
struct DraftConversationTests {
    /// A workspace of its own: what a draft remembers is kept per workspace.
    private func workspace(_ hub: FakeHub) async -> WorkspaceSession {
        let session = WorkspaceSession(id: "draft-" + UUID().uuidString, name: "Demo", hub: hub)
        await session.refresh()
        return session
    }

    private func until(_ done: () -> Bool) async {
        for _ in 0..<300 where !done() {
            try? await Task.sleep(for: .milliseconds(10))
        }
    }

    @Test func theFirstMessageStartsASessionNamedAfterIt() async throws {
        let hub = FakeHub()
        let session = await workspace(hub)
        let model = session.draft(in: nil)
        #expect(session.draft(in: nil) === model)
        #expect(model.machine?.id == "mach_studio")
        #expect(model.folder.isEmpty)
        #expect(model.block == nil)
        #expect(!model.canSend)
        await model.loadInfo()
        #expect(model.info?.newDir == "~/myco")
        // An AI the computer has not installed is said, with how to install it.
        model.cli = "gemini"
        #expect(model.aiNote?.command == "npm install -g @google/gemini-cli")
        model.cli = "codex"
        #expect(model.aiNote == nil)

        model.text = "  把首页的下载按钮改一下\n细节见截图"
        #expect(model.canSend)
        model.send()
        #expect(model.job?.busy == true)
        #expect(model.locked)
        await until { model.job?.done == true }
        let job = try #require(model.job)
        #expect(job.done)
        #expect(job.failure == nil)
        let made = try #require(await hub.spawned.last)
        #expect(made.request.cli == "codex")
        #expect(made.request.displayName == "把首页的下载按钮改一下")
        #expect(made.request.dir.hasPrefix("~/myco/codex-"))
        #expect(made.request.access == "workspace")
        let sent = try #require(await hub.allMessages().last)
        #expect(sent.to == job.agent)
        #expect(sent.body == "把首页的下载按钮改一下\n细节见截图")
        #expect(model.text.isEmpty)
        // The next draft in this workspace starts where this one ran.
        let last = DraftMemory.last(of: session.id)
        #expect(last.machine == "mach_studio")
        #expect(last.cli == "codex")
        model.clear()
        #expect(model.job == nil)
    }

    @Test func inAProjectItJoinsFirstAndTheFirstOneLeads() async throws {
        let hub = FakeHub()
        let project = try await ProjectStart.create(title: "官网改版", goal: "", hub: hub)
        let session = await workspace(hub)
        let model = session.draft(in: project.name)
        model.text = "先列一个计划"
        model.send()
        await until { model.job?.done == true }
        let agent = try #require(model.job?.agent)
        let now = try #require(try await hub.projects().first { $0.name == project.name })
        #expect(now.members.first { $0.name == agent }?.role == "coordinator")
        let sent = try #require(await hub.allMessages().last)
        #expect(sent.project == project.name)
    }

    @Test func aComputerThatRefusesLeavesTheWordsToEditAgain() async throws {
        let hub = FakeHub()
        await hub.refuseSpawns("dir \"/etc\" is not allowed on this machine")
        let session = await workspace(hub)
        let model = session.draft(in: nil)
        model.text = "做点什么"
        model.send()
        await until { model.job?.busy == false }
        let job = try #require(model.job)
        #expect(job.failure != nil)
        #expect(job.agent == nil)
        #expect(!model.locked)
        // Nothing went: the words are still there, and can go again.
        #expect(model.text == "做点什么")
        #expect(model.canSend)
        await hub.refuseSpawns(nil)
        model.send()
        await until { model.job?.done == true }
        #expect(model.job?.done == true)
    }

    @Test func aFolderOutsideWhatTheComputerAllowsIsSaid() async throws {
        let hub = FakeHub()
        await hub.seedMachineInfo(MachineInfo(dirs: ["~/code"], newDir: "~/code/myco", home: "/Users/alice"), for: "mach_studio")
        let session = await workspace(hub)
        let model = session.draft(in: nil)
        await model.loadInfo()
        model.pickedFolder = "/tmp/x"
        #expect(model.block == .outside("Studio Mac", folder: "/tmp/x"))
        model.pickedFolder = "~/code/site"
        #expect(model.block == nil)
        model.pickedFolder = ""
        #expect(model.newFolder.hasPrefix("~/code/myco/claude-"))
    }
}
