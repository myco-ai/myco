import Foundation
import Testing
@testable import MycoUI

/// Agents' own names in messages: their names for people, links to their
/// chats; as the desktop reads them.
struct AgentNamesTests {
    let names = AgentNames([
        "cloud-7-claude-rmv6": "Cloud 7",
        "vps-codex-90aa": "运维",
        "coder": "Coder",
        "pm_codex": "",
    ])

    private func read(_ text: String) -> (text: String, links: [String]) {
        let linked = names.link(MarkdownBlock.inline(text))
        let links = linked.runs.compactMap { run in run.link.flatMap(AgentNames.agent(in:)) }
        return (String(linked.characters), links)
    }

    @Test func aNameReadsAsTheAgentsNameAndLinksToIt() {
        #expect(read("问一下 cloud-7-claude-rmv6 再说") == ("问一下 Cloud 7 再说", ["cloud-7-claude-rmv6"]))
        #expect(read("@vps-codex-90aa 看看磁盘。") == ("运维 看看磁盘。", ["vps-codex-90aa"]))
        // One without a name for people keeps its own.
        #expect(read("pm_codex, go") == ("pm_codex, go", ["pm_codex"]))
        // A short name people write, when it is no one else's.
        #expect(read("cloud-7 is on it") == ("Cloud 7 is on it", ["cloud-7-claude-rmv6"]))
        #expect(AgentNames.agent(in: names.url(for: "vps-codex-90aa")!) == "vps-codex-90aa")
        #expect(AgentNames.agent(in: URL(string: "https://example.com/vps-codex-90aa")!) == nil)
    }

    @Test func wordsCodeLinksPathsAndFilesAreLeftAlone() {
        // An ordinary word is never a name.
        #expect(read("the coder said") == ("the coder said", []))
        #expect(read("run `cloud-7-claude-rmv6` now").links.isEmpty)
        #expect(read("see [it](https://x.dev/a) cloud-7-claude-rmv6").links == ["cloud-7-claude-rmv6"])
        #expect(read("[cloud-7-claude-rmv6](https://x.dev/a)").links.isEmpty)
        #expect(read("/home/vps-codex-90aa/logs").links.isEmpty)
        #expect(read("notes/cloud-7.md and cloud-7.md").links.isEmpty)
        #expect(read("@console:vps-codex-90aa").links.isEmpty)
        #expect(read("vps-codex-90aab").links.isEmpty)
        // Bold around it stays bold.
        let bold = names.link(MarkdownBlock.inline("**vps-codex-90aa**"))
        #expect(String(bold.characters) == "运维")
        #expect(bold.runs.first?.inlinePresentationIntent?.contains(.stronglyEmphasized) == true)
    }

    @Test func onlyNamesThatCannotBeWordsAndUniqueShortNames() {
        #expect(AgentNames.linkable("cloud-7"))
        #expect(AgentNames.linkable("pm_codex"))
        #expect(!AgentNames.linkable("coder"))
        #expect(!AgentNames.linkable("a1"))
        #expect(!AgentNames.linkable("-x1"))
        let short = AgentNames.shortNames(["cloud-7-claude-rmv6": "", "cloud-7-codex-aa": "", "pm-2-x": ""])
        #expect(short["cloud-7"] == nil, "two agents start with it")
        #expect(short["cloud-7-claude"] == "cloud-7-claude-rmv6")
        #expect(short["pm-2"] == "pm-2-x")
        #expect(AgentNames([:]).link(AttributedString("cloud-7")) == AttributedString("cloud-7"))
    }
}
