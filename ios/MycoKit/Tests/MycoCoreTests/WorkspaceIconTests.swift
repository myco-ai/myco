import Testing
@testable import MycoCore

@Suite struct WorkspaceIconTests {
    @Test func aWorkspaceHasAColourOfItsOwnThatKeeps() {
        let first = WorkspaceIcon.standard(for: "https://team.myco.example")
        #expect(first == WorkspaceIcon.standard(for: "https://team.myco.example"))
        #expect((0..<WorkspaceIcon.tintCount).contains(first.tint))
        #expect(first.mark == nil && !first.photo, "the first letter, on a colour")
        // Different workspaces spread over the colours.
        let tints = Set((0..<40).map { WorkspaceIcon.standard(for: "ws-\($0)").tint })
        #expect(tints.count > 4)
    }

    @Test func aChoiceIsKeptAndReadBack() {
        for icon in [
            WorkspaceIcon(tint: 3), WorkspaceIcon(tint: 0, mark: "leaf.fill"), WorkspaceIcon(tint: 7, photo: true),
        ] {
            #expect(WorkspaceIcon(encoded: icon.encoded) == icon, "\(icon.encoded)")
        }
        #expect(WorkspaceIcon(tint: 1, mark: "bolt.fill").encoded == "tint=1;mark=bolt.fill")
    }

    @Test func whatCannotBeReadIsNoChoice() {
        #expect(WorkspaceIcon(encoded: "") == nil)
        #expect(WorkspaceIcon(encoded: "tint=99") == nil)
        #expect(WorkspaceIcon(encoded: "mark=leaf.fill") == nil)
        // A symbol not offered (here) draws the letter; unknown parts are skipped.
        #expect(WorkspaceIcon(encoded: "tint=2;mark=trash;glow")?.mark == nil)
        #expect(WorkspaceIcon(tint: -1).tint == WorkspaceIcon.tintCount - 1)
    }

    @Test func theLetterIsTheFirstOfTheName() {
        #expect(WorkspaceIcon.letter(of: "  team") == "T")
        #expect(WorkspaceIcon.letter(of: "团队") == "团")
        #expect(WorkspaceIcon.letter(of: "") == "?")
    }
}
