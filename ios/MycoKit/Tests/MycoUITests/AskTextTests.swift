import Testing
@testable import MycoUI

/// An agent's question as `myco message ask` writes it.
struct AskTextTests {
    @Test func theChoicesAreTheTrailingNumberedList() {
        let ask = AskText.parse("评测用哪个数据集？\n1. 小集 — 5 分钟跑完\n2. 全集\n")
        #expect(ask.question == "评测用哪个数据集？")
        #expect(ask.options == [.init(label: "小集", detail: "5 分钟跑完"), .init(label: "全集", detail: "")])
    }

    @Test func aQuestionWithoutChoicesIsAllQuestion() {
        let ask = AskText.parse("1. 先看这个\n然后告诉我怎么办？")
        #expect(ask.question == "1. 先看这个\n然后告诉我怎么办？")
        #expect(ask.options.isEmpty)
    }
}
