import XCTest

/// The risky parts of a conversation, in a simulator: where a long one
/// opens and how it scrolls, the keyboard coming and going, going back
/// with a swipe, and a task's steps.
final class ConversationTests: XCTestCase {
    static let lastReply = "这是最后一条回复。"

    @MainActor
    private func launch(_ arguments: [String], language: String = "en", appearance: String = "light") -> XCUIApplication {
        let app = XCUIApplication()
        app.launchArguments = ["-myco-lang", language, "-myco-appearance", appearance] + (arguments.contains("-myco-start") ? arguments : ["-myco-start", "demo"] + arguments)
        app.launch()
        return app
    }

    /// Saves what is on screen to $MYCO_SHOTS_DIR, when set (to look at it).
    @MainActor
    private func snap(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["MYCO_SHOTS_DIR"], !dir.isEmpty else { return }
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
    }

    /// Swipes from the left edge to the right: the system's "back".
    @MainActor
    private func swipeBack(_ app: XCUIApplication) {
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.01, dy: 0.5))
        from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.85, dy: 0.5)))
    }

    @MainActor
    func testMessagesShowTheirPicturesAndFiles() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f"])
        // What I sent came with a picture; the answer with a file.
        let picture = app.buttons["attachment.picture"].firstMatch
        XCTAssertTrue(picture.waitForExistence(timeout: 20), "a picture shows as a thumbnail")
        let file = app.buttons["attachment.file"].firstMatch
        XCTAssertTrue(file.exists, "another file shows as a row")
        XCTAssertTrue(file.label.contains("会议结论.md"), "with its name")
        snap("files-in-messages")

        // The plus button offers where a file can come from.
        app.descendants(matching: .any)["composer.attach"].tap()
        XCTAssertTrue(app.buttons["Photo Library"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Choose Files"].exists)
        snap("files-menu")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25)).tap()

        // A tap on a file opens it in the system's preview, under its own name.
        XCTAssertTrue(file.waitForExistence(timeout: 5))
        file.tap()
        XCTAssertTrue(
            app.staticTexts["会议结论.md"].waitForExistence(timeout: 10) || app.navigationBars["会议结论.md"].exists
                || app.staticTexts["会议结论"].exists,
            "the file opens")
        // Markdown is laid out, not shown as plain text; its source is a tap away.
        XCTAssertTrue(app.descendants(matching: .any)["markdown.rendered"].waitForExistence(timeout: 5), "laid out")
        snap("files-preview")
        app.segmentedControls["markdown.mode"].buttons["Source"].tap()
        XCTAssertTrue(app.descendants(matching: .any)["markdown.source"].waitForExistence(timeout: 5))
        app.buttons["markdown.close"].tap()
        XCTAssertFalse(app.descendants(matching: .any)["markdown.viewer"].waitForExistence(timeout: 2))
    }

    @MainActor
    func testPickedFilesWaitAboveTheInputAndGoWithTheMessage() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-attach", "studio-claude-c41f"])
        let tiles = app.descendants(matching: .any).matching(identifier: "composer.file")
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(tiles.firstMatch.waitForExistence(timeout: 20), "what was picked shows above the input")
        expectation(for: NSPredicate(format: "count == 2"), evaluatedWith: tiles)
        // Once they are in the workspace they can go, with no words at all.
        expectation(for: NSPredicate(format: "enabled == true"), evaluatedWith: submit)
        waitForExpectations(timeout: 10)
        snap("files-tray")

        // One is taken off again.
        app.buttons.matching(identifier: "composer.file.remove").element(boundBy: 1).tap()
        expectation(for: NSPredicate(format: "count == 1"), evaluatedWith: tiles)
        waitForExpectations(timeout: 5)

        let before = app.buttons.matching(identifier: "attachment.picture").count
        submit.tap()
        expectation(for: NSPredicate(format: "count == 0"), evaluatedWith: tiles)
        expectation(for: NSPredicate(format: "count == %d", before + 1), evaluatedWith: app.buttons.matching(identifier: "attachment.picture"))
        waitForExpectations(timeout: 10)
        snap("files-sent")
    }

    @MainActor
    func testSpeakingWritesIntoTheInput() {
        // The microphone hears a script here: nobody speaks to a simulator.
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-dictation", "scripted"])
        let mic = app.buttons["composer.mic"]
        XCTAssertTrue(mic.waitForExistence(timeout: 20), "the microphone is in the input")
        let input = app.descendants(matching: .any)["composer.input"]
        // The controls sit under the words: what adds to a message on the
        // left, the button that sends it alone on the right, far enough
        // from the microphone that one is never hit for the other, and
        // each large enough to hit without aiming.
        let send = app.descendants(matching: .any)["composer.submit"]
        let attach = app.descendants(matching: .any)["composer.attach"]
        XCTAssertLessThan(mic.frame.midX, app.frame.midX, "the microphone is on the left")
        XCTAssertGreaterThan(send.frame.midX, app.frame.width * 0.8, "the send button is at the right edge")
        XCTAssertGreaterThan(send.frame.minX - mic.frame.maxX, 150, "a whole card apart")
        for control in [mic, send, attach] {
            XCTAssertGreaterThanOrEqual(control.frame.width, 44, "wide enough to hit")
            XCTAssertGreaterThanOrEqual(control.frame.height, 44, "tall enough to hit")
        }
        XCTAssertGreaterThanOrEqual(input.frame.width, app.frame.width * 0.8, "the words get the whole width")
        XCTAssertGreaterThan(send.frame.minY, input.frame.maxY - 1, "the controls are under the words")
        snap("composer-empty")
        mic.tap()
        // The words grow into the box, a new sentence after the one before.
        expectation(for: NSPredicate(format: "value CONTAINS %@", "帮我看一下下载页然后改一下标题"), evaluatedWith: input)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(mic.isSelected, "it shows that it is listening")
        snap("dictation-listening")
        XCTAssertTrue(mic.isHittable, "the microphone stays there while there are words: speaking can go on")
        mic.tap()
        expectation(for: NSPredicate(format: "selected == false"), evaluatedWith: mic)
        waitForExpectations(timeout: 5)
        XCTAssertTrue((input.value as? String ?? "").contains("然后改一下标题"), "what was heard stays")
        XCTAssertTrue(app.descendants(matching: .any)["composer.submit"].isEnabled, "and can be sent")
    }

    @MainActor
    func testAMicrophoneThatMayNotListenSaysWhereToAllowIt() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-dictation", "denied"])
        let mic = app.buttons["composer.mic"]
        XCTAssertTrue(mic.waitForExistence(timeout: 20))
        mic.tap()
        let note = app.descendants(matching: .any)["dictation.note"]
        XCTAssertTrue(note.waitForExistence(timeout: 5), "it says why it does not listen")
        XCTAssertTrue(app.buttons["Settings"].exists, "and where to allow it")
        snap("dictation-denied")
    }

    /// How long a long conversation takes to open from the chats list,
    /// the first time and again (its model is kept). Prints the times; the
    /// app logs each stage under dev.myco.ios / open.
    @MainActor
    func testALongConversationOpensQuicklyFromTheList() {
        let app = launch(["-myco-start", "long"])
        let row = app.buttons["chat.agent:studio-claude-c41f"]
        XCTAssertTrue(row.waitForExistence(timeout: 15))
        let last = app.staticTexts["这是最后一条回复。"]
        var times: [Double] = []
        for _ in 0..<3 {
            let began = Date()
            row.tap()
            XCTAssertTrue(last.waitForExistence(timeout: 15), "the newest message shows")
            times.append(Date().timeIntervalSince(began))
            app.navigationBars.buttons.element(boundBy: 0).tap()
            XCTAssertTrue(row.waitForExistence(timeout: 5))
        }
        // And another conversation, opened for the first time.
        let other = app.buttons["chat.agent:studio-codex-e07b"]
        if other.exists {
            let began = Date()
            other.tap()
            XCTAssertTrue(app.descendants(matching: .any)["composer.input"].waitForExistence(timeout: 15))
            times.append(Date().timeIntervalSince(began))
        }
        print("open-times: " + times.map { String(format: "%.2fs", $0) }.joined(separator: " "))
        // (The test's own waiting is most of these times: the app's log
        // has the real ones. This only catches an opening gone slow.)
        XCTAssertLessThan(times.max() ?? 0, 4.0, "opening is quick")
    }

    @MainActor
    func testIncomingCallWaitsForAnswerAndStopsInBackground() {
        // (`-myco-notifications fresh`: a call from a muted chat or in quiet
        // hours never rings, so what an earlier run chose must not count.)
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-voice", "scripted", "-myco-notifier", "recorded", "-myco-notifications", "fresh", "-myco-incoming", "pending"])
        let offer = app.alerts["Agent calling"]
        XCTAssertTrue(offer.waitForExistence(timeout: 20))
        XCTAssertFalse(app.descendants(matching: .any)["voice.full"].exists, "an alert never opens the microphone")
        XCTAssertTrue(offer.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "consultation only")).firstMatch.exists)
        snap("incoming-call-consent")
        offer.buttons["Answer"].tap()
        let full = app.descendants(matching: .any)["voice.full"]
        XCTAssertTrue(full.waitForExistence(timeout: 15), "explicit Answer starts voice in the original chat")
        snap("incoming-call-answered")
        XCUIDevice.shared.press(.home)
        app.activate()
        XCTAssertTrue(app.descendants(matching: .any)["composer.submit"].waitForExistence(timeout: 10))
        XCTAssertFalse(full.exists, "backgrounding ends this foreground-only call")
        XCTAssertFalse(offer.waitForExistence(timeout: 6), "the ended call cannot ring again")
    }

    @MainActor
    func testDecliningIncomingCallDoesNotStartVoiceOrRedial() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-voice", "scripted", "-myco-notifier", "recorded", "-myco-notifications", "fresh", "-myco-incoming", "pending"])
        let offer = app.alerts["Agent calling"]
        XCTAssertTrue(offer.waitForExistence(timeout: 20))
        offer.buttons["Decline"].tap()
        XCTAssertFalse(offer.waitForExistence(timeout: 6))
        XCTAssertFalse(app.descendants(matching: .any)["voice.full"].exists)
        XCTAssertFalse(app.buttons["voice.hangup"].exists)
    }

    @MainActor
    func testAVoiceChatHearsAnswersAndPassesOn() {
        // Nobody speaks to a simulator and there is no key: the microphone
        // hears a script, a scripted model answers, the voice is silent.
        let app = launch(["-myco-route", "agent:studio-codex-e07b", "-myco-voice", "scripted"])
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 20))
        XCTAssertEqual(submit.label, "Voice chat", "nothing typed: the round button starts a voice chat")
        snap("voice-entry")
        submit.tap()

        // The call starts full screen over the chat, as in ChatGPT.
        let full = app.descendants(matching: .any)["voice.full"]
        XCTAssertTrue(full.waitForExistence(timeout: 5), "a call starts full screen")
        for control in [app.buttons["voice.mute"], app.buttons["voice.hangup"], app.buttons["voice.fold"]] {
            XCTAssertGreaterThanOrEqual(control.frame.width, 44, "wide enough to hit")
            XCTAssertGreaterThanOrEqual(control.frame.height, 44, "tall enough to hit")
        }

        // The agent says hello first, then answers about its own work.
        let greeting = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@", "voice.line.voice", "Hi, I'm here.")).firstMatch
        XCTAssertTrue(greeting.waitForExistence(timeout: 5))
        XCTAssertTrue(greeting.label.contains("翻译"), "the caption is the agent's, not another speaker")
        let answer = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@", "voice.line.voice", "I'm checking the links")).firstMatch
        XCTAssertTrue(answer.waitForExistence(timeout: 10), "the voice answers")
        expectation(for: NSPredicate(format: "label CONTAINS %@", "checking the links"), evaluatedWith: answer)
        waitForExpectations(timeout: 10)
        snap("voice-answer")

        // What is wanted goes to the agent as if typed, marked as said.
        let action = app.descendants(matching: .any).matching(identifier: "voice.line.action").firstMatch
        XCTAssertTrue(action.waitForExistence(timeout: 25), "the call says what I started")
        XCTAssertTrue(action.label.contains("On it:"), action.label)
        XCTAssertFalse(action.label.contains("Handed to"), action.label)
        snap("voice-full")

        // Minimized, the call is a bar docked above the input, the whole
        // talk in it.
        app.buttons["voice.fold"].tap()
        let bar = app.descendants(matching: .any)["voice.bar"]
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "the call shows above the input")
        XCTAssertFalse(full.exists)
        let input = app.descendants(matching: .any)["composer.input"]
        XCTAssertLessThan(bar.frame.maxY, input.frame.minY + 1, "above the words")
        XCTAssertFalse(app.buttons["composer.mic"].exists, "the microphone is the call's while it is on")
        XCTAssertNotEqual(submit.label, "Voice chat", "one call at a time")
        XCTAssertTrue(app.buttons["voice.expand"].exists, "and it goes full screen again")
        for control in [app.buttons["voice.mute"], app.buttons["voice.hangup"], app.buttons["voice.expand"]] {
            XCTAssertGreaterThanOrEqual(control.frame.width, 44, "wide enough to hit")
            XCTAssertGreaterThanOrEqual(control.frame.height, 44, "tall enough to hit")
        }
        let mark = app.buttons["voice.mark"].firstMatch
        XCTAssertTrue(mark.waitForExistence(timeout: 10), "the message in the conversation carries the voice mark")
        XCTAssertTrue(app.staticTexts["顺便把标题也改短一点"].exists, "and reads as what was asked, without the note under it")
        // The streamed reply can push its earlier voice mark above the navigation
        // bar. Existence in the accessibility tree alone is not a tappable target.
        let list = app.scrollViews.firstMatch
        let navigationBottom = app.navigationBars.firstMatch.frame.maxY
        for _ in 0..<4 {
            if mark.isHittable && mark.frame.minY > navigationBottom { break }
            list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3))
                .press(forDuration: 0.05, thenDragTo: list.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)))
        }
        XCTAssertTrue(mark.isHittable, "scroll the voice mark into the message viewport before tapping")
        XCTAssertGreaterThan(mark.frame.minY, navigationBottom)
        snap("voice-passed-on")
        mark.tap()
        XCTAssertTrue(app.staticTexts["As said: 顺便把标题也改短一点"].waitForExistence(timeout: 3), "a tap shows the words as heard")

        // Muting, then hanging up: the bar goes and the microphone is back.
        // (Once it has finished what it was saying, the bar says so.)
        app.buttons["voice.mute"].tap()
        expectation(for: NSPredicate(format: "label == %@", "Muted"), evaluatedWith: app.staticTexts["voice.state"])
        waitForExpectations(timeout: 25)
        snap("voice-muted")
        app.buttons["voice.hangup"].tap()
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: bar)
        waitForExpectations(timeout: 5)
        XCTAssertTrue(app.buttons["composer.mic"].waitForExistence(timeout: 3))
    }

    @MainActor
    func testAChineseVoiceGreetsAndTakesOnItsOwnWork() {
        let app = launch(["-myco-route", "agent:studio-codex-e07b", "-myco-voice", "scripted"], language: "zh")
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 20))
        submit.tap()
        let greeting = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@ AND label CONTAINS %@", "voice.line.voice", "我在")).firstMatch
        XCTAssertTrue(greeting.waitForExistence(timeout: 5))
        XCTAssertTrue(greeting.label.contains("翻译"))
        let action = app.descendants(matching: .any).matching(identifier: "voice.line.action").firstMatch
        XCTAssertTrue(action.waitForExistence(timeout: 25))
        XCTAssertTrue(action.label.contains("开始做："), action.label)
        XCTAssertFalse(action.label.contains("交给"), action.label)
        snap("voice-identity-zh")
        app.buttons["voice.hangup"].tap()
    }

    @MainActor
    func testAVoiceChatGoesOnWhenItsChatIsLeft() {
        let app = launch(["-myco-route", "agent:studio-codex-e07b", "-myco-voice", "scripted"])
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 20))
        submit.tap()
        let fold = app.buttons["voice.fold"]
        XCTAssertTrue(fold.waitForExistence(timeout: 5), "it starts full screen")
        fold.tap()
        let bar = app.descendants(matching: .any)["voice.bar"]
        XCTAssertTrue(bar.waitForExistence(timeout: 5))
        let strip = app.buttons["call.strip"]
        XCTAssertFalse(strip.exists, "in its own chat the call is the bar above the input")

        // Leaving the chat does not hang up: a strip at the top says how
        // the call goes, and with whom.
        swipeBack(app)
        XCTAssertTrue(strip.waitForExistence(timeout: 5), "the call goes on, in a strip at the top")
        XCTAssertTrue(strip.label.contains("翻译"), strip.label)
        XCTAssertFalse(bar.exists)
        XCTAssertTrue(app.buttons["call.strip.mute"].exists)
        XCTAssertTrue(app.buttons["call.strip.hangup"].exists)
        snap("call-strip")

        // In another chat the round button would take the call's place,
        // and says so; the microphone is the call's meanwhile.
        app.buttons["chat.agent:studio-claude-c41f"].tap()
        XCTAssertTrue(submit.waitForExistence(timeout: 10))
        XCTAssertTrue(submit.label.hasPrefix("Hang up with 翻译"), submit.label)
        XCTAssertFalse(app.buttons["composer.mic"].exists)
        XCTAssertTrue(strip.exists, "still on")
        snap("call-strip-elsewhere")

        // A tap on the strip goes back to the call's chat: the bar again.
        strip.tap()
        XCTAssertTrue(bar.waitForExistence(timeout: 10))
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: strip)
        waitForExpectations(timeout: 5)

        // Hung up from the strip, elsewhere: it goes.
        swipeBack(app)
        XCTAssertTrue(strip.waitForExistence(timeout: 5))
        app.buttons["call.strip.hangup"].tap()
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: strip)
        waitForExpectations(timeout: 5)
    }

    @MainActor
    func testWithoutVoiceSetUpTheButtonOnlySends() {
        // No key on this simulator: the round button is Send, as always.
        let app = launch(["-myco-route", "agent:studio-codex-e07b"])
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 20))
        XCTAssertEqual(submit.label, "Send")
        XCTAssertFalse(submit.isEnabled, "nothing typed: nothing to send, and no voice chat to start")
    }

    @MainActor
    func testAVoiceChatWithoutTheMicrophoneSaysWhereToAllowIt() {
        let app = launch(["-myco-route", "agent:studio-codex-e07b", "-myco-voice", "denied"])
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 20))
        submit.tap()
        let note = app.descendants(matching: .any)["dictation.note"]
        XCTAssertTrue(note.waitForExistence(timeout: 5), "it says why the call ended")
        XCTAssertTrue(app.buttons["Settings"].exists, "and where to allow it")
        XCTAssertFalse(app.descendants(matching: .any)["voice.bar"].exists)
        XCTAssertFalse(app.descendants(matching: .any)["voice.full"].exists)
    }

    @MainActor
    func testATaskThatWaitsReadsAsAMessageNotAState() {
        // The notes helper set my task aside: a few words under what I
        // asked say it answers later, and no line of its own says so.
        var app = launch(["-myco-start", "waiting", "-myco-route", "agent:studio-claude-c41f"])
        let receipt = app.staticTexts["message.receipt"]
        XCTAssertTrue(receipt.waitForExistence(timeout: 20), "a task not started has a few words under it")
        XCTAssertEqual(receipt.label, "Will answer later")
        XCTAssertFalse(app.staticTexts["Set aside; it answers later"].exists, "no line of state hangs under the task")
        // It is free meanwhile: what I type is a new message, not an addition.
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertEqual(submit.label, "Send")
        snap("waiting-held")
        app.terminate()

        // The coordinator handed work out and its turn ended: what it said
        // last stands; nothing says "waiting for".
        app = launch(["-myco-start", "waiting", "-myco-route", "project:myco-ios"])
        XCTAssertTrue(app.descendants(matching: .any)["composer.input"].waitForExistence(timeout: 20))
        XCTAssertTrue(app.buttons["steps.summary"].firstMatch.waitForExistence(timeout: 20), "its run is on the page")
        XCTAssertFalse(app.staticTexts["Waiting for 测试"].exists)
        XCTAssertFalse(app.descendants(matching: .any)["message.receipt"].exists, "it began: nothing under what I asked")
        // Its turn is over: the input is a plain message box again, with
        // nothing to stop.
        XCTAssertEqual(app.descendants(matching: .any)["composer.submit"].label, "Send")
        snap("waiting-for")
    }

    @MainActor
    func testAMessageCanBeTakenOutOfMyViewAndBack() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f"])
        let mine = app.staticTexts["帮我把昨天的会议记录整理成三条结论。"]
        XCTAssertTrue(mine.waitForExistence(timeout: 20))
        mine.press(forDuration: 1.0)
        let delete = app.buttons["Delete (from your view only)"]
        XCTAssertTrue(delete.waitForExistence(timeout: 5), "a long press offers to delete it")
        snap("delete-menu")
        delete.tap()
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: mine)
        waitForExpectations(timeout: 5)
        // For a moment it can be taken back.
        let undo = app.buttons["delete.undo"]
        XCTAssertTrue(undo.waitForExistence(timeout: 3))
        snap("delete-undo")
        undo.tap()
        XCTAssertTrue(mine.waitForExistence(timeout: 5), "undo brings it back")
    }

    @MainActor
    func testASlowConversationShowsItsShapeThenFadesIn() {
        // Every answer of the demo takes a while, as on a bad connection:
        // the shape shows (after 160 ms) for a good two seconds, and the
        // steps (one answer) still come well within the first look's
        // patience (1.5 s after the page). At 1500 ms an answer took as
        // long as that patience, and whether the steps came with the page
        // was a coin toss.
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-latency", "1000"])
        let skeleton = app.descendants(matching: .any)["conversation.skeleton"]
        XCTAssertTrue(skeleton.waitForExistence(timeout: 20), "while it loads, the page shows the shape of a conversation")
        snap("loading-skeleton")
        let answer = app.buttons["attachment.file"].firstMatch
        XCTAssertTrue(answer.waitForExistence(timeout: 30), "then the conversation is there")
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: skeleton)
        waitForExpectations(timeout: 5)
        // Whole at once: how the task was worked on came with it.
        XCTAssertTrue(app.descendants(matching: .any)["plan.card"].firstMatch.exists, "with its plan and steps, not filled in later")
        snap("loading-done")
    }

    @MainActor
    func testWhatIsSentShowsAtOnceMarkedAsOnItsWay() {
        // (Every answer takes a while here, as on a slow connection.)
        let app = launch(["-myco-route", "agent:studio-codex-e07b", "-myco-latency", "2000"])
        let input = app.descendants(matching: .any)["composer.input"]
        XCTAssertTrue(input.waitForExistence(timeout: 30))
        // (Once the conversation itself has come: nothing was said in it yet.)
        XCTAssertTrue(app.staticTexts["What should 翻译 do for you?"].waitForExistence(timeout: 40))
        input.tap()
        input.typeText("Translate the readme")
        app.buttons["composer.submit"].tap()
        // On the page before the workspace has answered, and said to be on its way.
        let sending = app.descendants(matching: .any)["message.sending"]
        XCTAssertTrue(sending.waitForExistence(timeout: 1.5), "what I sent is marked as being sent")
        XCTAssertTrue(app.staticTexts["Translate the readme"].exists, "and shows at once")
        XCTAssertFalse((input.value as? String ?? "").contains("Translate"), "the input is empty again")
        XCTAssertEqual(app.keyboards.count, 0, "the keyboard is out of the way")
        snap("sending")
        // Then it is simply there.
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: sending)
        waitForExpectations(timeout: 20)
        XCTAssertTrue(app.staticTexts["Translate the readme"].exists, "it stays when the workspace has it")
    }

    @MainActor
    func testWhatTheAgentOffersToSayNextIsATapAway() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f"])
        let input = app.descendants(matching: .any)["composer.input"]
        XCTAssertTrue(input.waitForExistence(timeout: 30))
        // The notes helper answered, and offers what I may want to say next.
        let offer = app.buttons["suggestion.row"]
        XCTAssertTrue(offer.waitForExistence(timeout: 20), "the agent's suggestion shows above the empty input")
        XCTAssertTrue(offer.label.contains("把这三条结论发到项目里"))
        snap("suggestion")
        offer.tap()
        // It is in the input now, to edit or send; the offer is gone.
        XCTAssertTrue((input.value as? String ?? "").contains("把这三条结论发到项目里"), "a tap writes it into the input")
        XCTAssertFalse(offer.exists, "with something in the input, nothing is offered")
        app.buttons["composer.submit"].tap()
        XCTAssertTrue(app.staticTexts["把这三条结论发到项目里"].waitForExistence(timeout: 10), "and it sends like anything typed")
        XCTAssertFalse(offer.waitForExistence(timeout: 2), "what was offered was for the task before")
    }

    @MainActor
    func testAFileAboutToGoCanBeLookedAtFirst() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-attach", "studio-claude-c41f"])
        let open = app.buttons.matching(identifier: "composer.file.open")
        XCTAssertTrue(open.firstMatch.waitForExistence(timeout: 20), "what was picked shows above the input")
        // A tap on the picture opens it full size, to see it is the right one.
        let submit = app.descendants(matching: .any)["composer.submit"]
        XCTAssertTrue(submit.isHittable)
        open.firstMatch.tap()
        // The picture viewer covers the page.
        expectation(for: NSPredicate(format: "hittable == false"), evaluatedWith: submit)
        waitForExpectations(timeout: 10)
        let viewer = app.descendants(matching: .any)["picture.viewer"]
        XCTAssertTrue(viewer.waitForExistence(timeout: 5), "it is the picture viewer")
        XCTAssertTrue(app.buttons["picture.share"].exists, "it can be shared or saved")
        snap("files-look")
        // Its close button closes it.
        app.buttons["picture.close"].tap()
        // It is still waiting to go.
        expectation(for: NSPredicate(format: "hittable == true"), evaluatedWith: submit)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(open.firstMatch.exists)
        XCTAssertTrue(submit.isEnabled)
        // A drag down closes it too, as in chat apps.
        open.firstMatch.tap()
        XCTAssertTrue(viewer.waitForExistence(timeout: 5))
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.35))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85)), withVelocity: .fast, thenHoldForDuration: 0)
        expectation(for: NSPredicate(format: "hittable == true"), evaluatedWith: submit)
        waitForExpectations(timeout: 10)
        XCTAssertFalse(viewer.exists)
    }

    @MainActor
    func testAMessagesPicturesOpenOverTheScreenAndCloseWithADragDown() {
        // The coordinator's answer has three sketches.
        let app = launch(["-myco-route", "agent:cloud-lead"])
        let picture = app.buttons["attachment.picture"].firstMatch
        XCTAssertTrue(picture.waitForExistence(timeout: 30))
        picture.tap()
        let viewer = app.descendants(matching: .any)["picture.viewer"]
        XCTAssertTrue(viewer.waitForExistence(timeout: 10))
        let count = app.staticTexts["picture.count"]
        XCTAssertTrue(count.waitForExistence(timeout: 5))
        XCTAssertEqual(count.label, "1 / 3")
        snap("picture-viewer")
        // Sideways: the next one.
        app.swipeLeft()
        expectation(for: NSPredicate(format: "label == %@", "2 / 3"), evaluatedWith: count)
        waitForExpectations(timeout: 5)
        // Down: back in the conversation.
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.35))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.85)), withVelocity: .fast, thenHoldForDuration: 0)
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: viewer)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(picture.isHittable)
    }

    @MainActor
    func testSearchFindsMessagesAndWordsInAConversation() {
        // The chats page: what is typed is looked for in messages too.
        let app = launch(["-myco-route", "tab:chats"])
        let field = app.searchFields.firstMatch
        XCTAssertTrue(field.waitForExistence(timeout: 20))
        field.tap()
        field.typeText("Tab")
        let hit = app.buttons.matching(identifier: "search.message").firstMatch
        XCTAssertTrue(hit.waitForExistence(timeout: 10), "a message that says it")
        snap("search")
        hit.tap()
        // Its conversation opens on it, finding those words.
        let count = app.staticTexts["find.count"]
        XCTAssertTrue(count.waitForExistence(timeout: 15))
        XCTAssertTrue(count.label.contains("/"), count.label)
        snap("search-in-conversation")
        app.buttons["find.done"].tap()
        XCTAssertFalse(count.exists)
        // From the conversation's menu.
        app.buttons["conversation.more"].tap()
        app.buttons["Search this conversation"].tap()
        let text = app.textFields["find.text"]
        XCTAssertTrue(text.waitForExistence(timeout: 5))
        text.typeText("底部")
        XCTAssertTrue(count.waitForExistence(timeout: 5))
    }

    @MainActor
    func testPullingUpAtTheEndReadsTheConversationAgain() {
        // (Every answer takes a while here, as on a slow connection: the
        // refresh is still going when the finger has let go.)
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-latency", "1500"])
        XCTAssertTrue(app.descendants(matching: .any)["composer.input"].waitForExistence(timeout: 30))
        XCTAssertTrue(app.buttons["attachment.picture"].firstMatch.waitForExistence(timeout: 40), "the conversation is open")
        let spinner = app.descendants(matching: .any)["conversation.refreshing"]
        XCTAssertFalse(spinner.exists)
        // A finger pulls the end of the conversation up, past where it stops.
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.62))
        from.press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.2)))
        XCTAssertTrue(spinner.waitForExistence(timeout: 3), "pulling up past the end refreshes, and shows that it does")
        snap("refresh-end")
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: spinner)
        waitForExpectations(timeout: 30)
        XCTAssertTrue(app.buttons["attachment.picture"].firstMatch.exists, "the conversation is still there")
    }

    @MainActor
    func testALongConversationOpensAtItsEndAndScrolls() {
        let app = launch(["-myco-start", "long", "-myco-route", "agent:studio-claude-c41f"])
        let last = app.staticTexts[Self.lastReply]
        XCTAssertTrue(last.waitForExistence(timeout: 20), "it opens at the newest message")
        XCTAssertTrue(last.isHittable, "which is on screen, above the input")
        let input = app.descendants(matching: .any)["composer.input"]
        XCTAssertLessThanOrEqual(last.frame.maxY, input.frame.minY, "not under the input")
        snap("long-bottom")

        // Up through the history: older messages come, the newest leaves.
        let list = app.scrollViews.firstMatch
        for _ in 0..<4 { list.swipeDown(velocity: .fast) }
        XCTAssertFalse(last.exists && last.isHittable, "scrolling up leaves the end behind")
        snap("long-scrolled-up")

        // Away from the end, a button leads back to it.
        let toEnd = app.buttons["conversation.toEnd"]
        XCTAssertTrue(toEnd.waitForExistence(timeout: 3), "a button offers the way back")
        toEnd.tap()
        expectation(for: NSPredicate(format: "hittable == true"), evaluatedWith: last)
        waitForExpectations(timeout: 5)
        XCTAssertFalse(toEnd.exists, "and goes away at the end")
        // The newest answer carries its row of actions.
        XCTAssertTrue(app.buttons["reply.copy"].exists, "the newest answer can be copied with one tap")
        for _ in 0..<3 { list.swipeDown(velocity: .fast) }

        // Saying something new brings the end back into view.
        input.tap()
        input.typeText("One more question")
        app.buttons["composer.submit"].tap()
        let mine = app.staticTexts["One more question"]
        XCTAssertTrue(mine.waitForExistence(timeout: 5), "what I said shows")
        XCTAssertTrue(mine.isHittable, "and the conversation is back at its end")
    }

    /// A cloud session left its inbox a quarter of an hour ago, its task
    /// quiet as long: the line under the task points to the session, in
    /// grey, and nothing says it is stuck.
    @MainActor
    func testATaskWhoseSessionWentAwayPointsToTheSession() {
        let app = launch(["-myco-start", "session", "-myco-route", "agent:cloud-claude-9d1e"])
        let line = app.descendants(matching: .any)["task.away"].firstMatch
        XCTAssertTrue(line.waitForExistence(timeout: 20), "the line under the task")
        XCTAssertTrue(app.staticTexts["It may be waiting for you in its session, or busy with something else"].exists)
        XCTAssertTrue(app.buttons["Look in the session"].exists, "with the way to its claude.ai session")
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "stuck")).firstMatch.exists, "not stuck")
        XCTAssertFalse(app.buttons["Nudge"].exists)
        snap("task-away")
    }

    /// Ops took a task two hours ago and has been quiet since: the line
    /// under it has one link and the rest behind ⋯, and the input is the
    /// ordinary one (nothing running to stop or add to).
    @MainActor
    func testAQuietTaskHasOneLinkAndThePlainInput() {
        let app = launch(["-myco-route", "agent:vps-codex-90aa"])
        let more = app.buttons["notice.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 20), "the quiet task's line has ⋯")
        XCTAssertTrue(app.buttons["Nudge"].exists, "and one link: nudge")
        let submit = app.buttons["composer.submit"]
        XCTAssertEqual(submit.label, "Send", "the input is the plain one: no stop")
        snap("quiet-task-line")
        more.tap()
        XCTAssertTrue(app.buttons["Stop"].waitForExistence(timeout: 3), "stop is behind ⋯")
        snap("quiet-task-more")
    }

    @MainActor
    func testScrollingToTheTopBringsOlderMessages() {
        let app = launch(["-myco-start", "long", "-myco-route", "agent:studio-claude-c41f"])
        XCTAssertTrue(app.staticTexts[Self.lastReply].waitForExistence(timeout: 20))
        // The newest page holds the last thirty questions (171 to 200).
        let older = app.staticTexts["第 150 个问题：这件事接下来怎么做？"]
        let list = app.scrollViews.firstMatch
        var swipes = 0
        while !older.exists, swipes < 40 {
            list.swipeDown(velocity: .fast)
            swipes += 1
        }
        XCTAssertTrue(older.exists, "scrolling past the first page loads the one before it")
    }

    @MainActor
    func testTheKeyboardComesAndGoesWithoutHidingTheEnd() throws {
        let app = launch(["-myco-start", "long", "-myco-route", "agent:studio-claude-c41f"])
        let last = app.staticTexts[Self.lastReply]
        XCTAssertTrue(last.waitForExistence(timeout: 20))
        let input = app.descendants(matching: .any)["composer.input"]
        let restingY = input.frame.minY
        input.tap()
        let keyboard = app.keyboards.firstMatch
        // With a hardware keyboard connected (the Simulator window open on a
        // Mac), the software keyboard stays below the screen: nothing to check.
        let onScreen = keyboard.waitForExistence(timeout: 5) && keyboard.frame.minY < app.frame.maxY - 20
        try XCTSkipUnless(onScreen, "this simulator shows no software keyboard (a hardware keyboard is connected)")

        XCTAssertLessThan(input.frame.minY, restingY, "the input rides up with the keyboard")
        XCTAssertLessThanOrEqual(input.frame.maxY, keyboard.frame.minY + 1, "and sits on top of it")
        XCTAssertTrue(last.isHittable, "the newest message is still on screen")
        XCTAssertLessThanOrEqual(last.frame.maxY, input.frame.minY, "above the input")
        snap("keyboard-up")

        // Dragging from the conversation down into the keyboard takes the
        // keyboard with it.
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.3))
        from.press(forDuration: 0.1, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.99)), withVelocity: .slow, thenHoldForDuration: 0.1)
        let gone = NSPredicate(format: "exists == false")
        expectation(for: gone, evaluatedWith: keyboard)
        waitForExpectations(timeout: 5)
        XCTAssertEqual(input.frame.minY, restingY, accuracy: 2, "the input is back where it rests")
        snap("keyboard-down")
    }

    @MainActor
    func testSwipingFromTheEdgeGoesBackOneLevelAtATime() {
        let app = launch(["-myco-route", "project:myco-ios"])
        let member = app.buttons["strip.studio-codex-7f3a"]
        XCTAssertTrue(member.waitForExistence(timeout: 20))
        member.tap()
        let title = app.buttons["conversation.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 5), "the member's page is on top")

        swipeBack(app)
        XCTAssertTrue(member.waitForExistence(timeout: 5), "one swipe: back on the project")
        XCTAssertFalse(title.exists, "the member's page is gone")

        swipeBack(app)
        XCTAssertTrue(app.buttons["project.myco-ios"].waitForExistence(timeout: 5), "another: back on the list of projects")
        XCTAssertTrue(app.buttons["tab.projects"].isHittable, "with the tab bar")
    }

    @MainActor
    func testATaskShowsItsPlanAndFoldsItsSteps() {
        let app = launch(["-myco-route", "project:myco-ios"])
        XCTAssertTrue(app.descendants(matching: .any)["plan.card"].waitForExistence(timeout: 20), "the plan is a card")
        XCTAssertTrue(app.staticTexts["1 of 4 done"].exists, "that counts what is done")
        let summaries = app.buttons.matching(identifier: "steps.summary")
        XCTAssertTrue(summaries.firstMatch.exists, "steps fold into one line")
        XCTAssertFalse(app.staticTexts["git status --short"].exists, "and never open by themselves")
        // What it thought is part of the steps, not prose on the page.
        let thought = app.staticTexts["先看现在的代码怎么组织的，再决定改哪里。"]
        XCTAssertFalse(thought.exists, "thinking is folded away too")
        snap("process-folded")
        summaries.element(boundBy: 0).tap()
        XCTAssertTrue(thought.waitForExistence(timeout: 3), "a tap shows what it thought")
        summaries.element(boundBy: 1).tap()
        XCTAssertTrue(app.staticTexts["git status --short"].waitForExistence(timeout: 3), "and a tap opens the commands it ran")
        snap("process-open")
    }

    @MainActor
    func testAMessageThatWasNotDeliveredSaysSoAndSendsAgain() {
        // Ops took my message several times and never began on it.
        let app = launch(["-myco-start", "session", "-myco-route", "agent:vps-codex-90aa"])
        let asked = app.staticTexts.matching(NSPredicate(format: "label == %@", "把 Hub 昨天的日志打包发我。"))
        XCTAssertTrue(asked.firstMatch.waitForExistence(timeout: 20))
        let why = app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "Not delivered: it picked this up several times")).firstMatch
        XCTAssertTrue(why.waitForExistence(timeout: 10), "what happened is said in words")
        XCTAssertFalse(app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "exhausted")).firstMatch.exists, "not as the workspace put it")
        snap("not-delivered")
        // One tap sends the same message again; the failed one stays.
        let again = app.buttons["Send again"]
        XCTAssertTrue(again.exists)
        XCTAssertEqual(asked.count, 1)
        again.tap()
        expectation(for: NSPredicate(format: "count == 2"), evaluatedWith: asked)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(why.exists, "the one that failed still says so")
        snap("not-delivered-sent-again")
    }

    @MainActor
    func testALongSessionShowsWhatItDoesUnderMyNewerMessage() {
        // The notes helper took my second message and goes on in the same
        // session: its steps and its update are still filed under the first.
        let app = launch(["-myco-start", "session", "-myco-route", "agent:studio-claude-c41f"])
        let second = app.staticTexts["第二场也一起整理，放进同一份里。"]
        XCTAssertTrue(second.waitForExistence(timeout: 20))
        let update = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "第二场的录音也拿到了")).firstMatch
        XCTAssertTrue(update.waitForExistence(timeout: 20), "what it reported since is on the page")
        XCTAssertGreaterThan(update.frame.minY, second.frame.maxY, "under my newer message, not above it")
        let summaries = app.buttons.matching(identifier: "steps.summary").allElementsBoundByIndex
        XCTAssertTrue(summaries.contains { $0.frame.minY > second.frame.maxY }, "and so are the steps it took since")
        XCTAssertTrue(summaries.contains { $0.frame.maxY < second.frame.minY }, "what it did before stays under the first")
        snap("long-session")
    }

    @MainActor
    func testTheModelItRunsWithIsBesideTheSendButtonAndSwitchesThere() {
        // The backend engineer runs Codex on my computer: mine to switch.
        var app = launch(["-myco-route", "agent:studio-codex-7f3a"])
        let run = app.descendants(matching: .any)["composer.run"].firstMatch
        XCTAssertTrue(run.waitForExistence(timeout: 20), "the model is beside the send button")
        XCTAssertTrue(run.label.contains("GPT-6 Sol · High"), run.label)
        snap("run-choice")
        run.tap()
        // Two rows that open: the model, and the effort.
        let models = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Model")).firstMatch
        XCTAssertTrue(models.waitForExistence(timeout: 5), "a tap offers to switch the model")
        XCTAssertTrue(app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Effort")).firstMatch.exists, "and the effort")
        XCTAssertTrue(
            app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "Now: GPT-6 Sol · High")).firstMatch.exists,
            "with what it runs on now, and when a switch applies")
        snap("run-choice-menu")
        models.tap()
        let other = app.buttons["GPT-6"]
        XCTAssertTrue(other.waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["Follow this computer"].exists)
        snap("run-choice-models")
        other.tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "GPT-6 · High"), evaluatedWith: run)
        waitForExpectations(timeout: 10)
        snap("run-choice-switched")
        app.terminate()

        // The coordinator runs in the cloud: its own session decides.
        app = launch(["-myco-route", "agent:cloud-lead"])
        let theirs = app.descendants(matching: .any)["composer.run"].firstMatch
        XCTAssertTrue(theirs.waitForExistence(timeout: 20))
        XCTAssertTrue(theirs.label.contains("Opus 5.5"), theirs.label)
        theirs.tap()
        let note = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "/model")).firstMatch
        XCTAssertTrue(note.waitForExistence(timeout: 5), "a tap says where it is switched")
        snap("run-choice-note")
    }

    @MainActor
    func testAnAgentOnAnotherVendorOffersThatVendorsModelsAndListsThemAgain() {
        // The tester runs Claude Code on DeepSeek with an API key: its
        // runner listed DeepSeek's models ten minutes ago.
        let app = launch(["-myco-route", "agent:studio-claude-55d0"])
        let run = app.descendants(matching: .any)["composer.run"].firstMatch
        XCTAssertTrue(run.waitForExistence(timeout: 20))
        run.tap()
        let source = app.descendants(matching: .any).matching(NSPredicate(format: "label BEGINSWITH %@", "Models as DeepSeek lists them")).firstMatch
        XCTAssertTrue(source.waitForExistence(timeout: 5), "the menu says where the models came from")
        XCTAssertTrue(source.label.contains("10 min ago"), source.label)
        let again = app.buttons["composer.run.listAgain"].firstMatch
        XCTAssertTrue(again.exists, "and offers to list them again")
        snap("provider-models-menu")
        let models = app.buttons.matching(NSPredicate(format: "label BEGINSWITH %@", "Model")).firstMatch
        models.tap()
        XCTAssertTrue(app.buttons["DeepSeek V4 Flash"].waitForExistence(timeout: 5), "DeepSeek's models, by the names it gave")
        XCTAssertFalse(app.buttons["Fable"].exists, "not Claude's own names")
        snap("provider-models-list")
        app.buttons["DeepSeek V4 Flash"].tap()
        // Listed again: just now.
        run.tap()
        XCTAssertTrue(app.buttons["composer.run.listAgain"].firstMatch.waitForExistence(timeout: 5))
        app.buttons["composer.run.listAgain"].firstMatch.tap()
        run.tap()
        let fresh = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", "just now")).firstMatch
        XCTAssertTrue(fresh.waitForExistence(timeout: 10), "listed again just now")
    }

    @MainActor
    func testAPageAnAgentPublishedIsACardThatOpensInTheApp() {
        // The tester made its checklist a web page and says where it is.
        let app = launch(["-myco-start", "session", "-myco-route", "agent:studio-claude-55d0"])
        let card = app.buttons["page.card"]
        XCTAssertTrue(card.waitForExistence(timeout: 20), "the link has a card under its message")
        XCTAssertTrue(card.label.contains("真机验证清单"), card.label)
        XCTAssertTrue(card.label.contains("Version 2"), card.label)
        XCTAssertTrue(card.label.contains("Published by 测试"), card.label)
        snap("page-card")
        card.tap()
        // Over the whole screen: its name and version, and the page itself.
        let title = app.descendants(matching: .any)["page.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 10))
        XCTAssertTrue(title.label.contains("真机验证清单"), title.label)
        let web = app.webViews.firstMatch
        XCTAssertTrue(web.waitForExistence(timeout: 10))
        // Its own files came: the words, the style, and the script's count.
        XCTAssertTrue(web.staticTexts["第 2 版"].waitForExistence(timeout: 15), "the page's first file is shown")
        XCTAssertTrue(web.staticTexts["2 / 4"].waitForExistence(timeout: 10), "its script ran")
        snap("page-open")
        app.buttons["page.close"].tap()
        XCTAssertTrue(card.waitForExistence(timeout: 5), "closing it is back in the conversation")
    }

    @MainActor
    func testAPageCardInShroomsSheetClosesItAndOpensThePage() {
        // A page of the workspace opens over the whole screen, which cannot
        // come over a sheet: Shroom's makes way first. In a chat, the page
        // opens over it as before, and closing it is back in the chat.
        let app = launch(["-myco-start", "session", "-myco-route", "sheet:superagent:studio-claude-55d0"])
        let close = app.buttons["superagent.close"]
        XCTAssertTrue(close.waitForExistence(timeout: 20))
        let card = app.buttons["page.card"]
        XCTAssertTrue(card.waitForExistence(timeout: 20), "the link has a card under its message")
        card.tap()
        let title = app.descendants(matching: .any)["page.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 10), "the page opens")
        XCTAssertTrue(title.label.contains("真机验证清单"), title.label)
        XCTAssertFalse(close.exists, "the sheet made way")
        app.buttons["page.close"].tap()
        // In the chat itself: as before.
        let row = app.buttons["chat.agent:studio-claude-55d0"]
        XCTAssertTrue(row.waitForExistence(timeout: 10), "closed, the chats it was over")
        row.tap()
        XCTAssertTrue(card.waitForExistence(timeout: 20))
        card.tap()
        XCTAssertTrue(title.waitForExistence(timeout: 10), "from a chat, the page opens too")
        app.buttons["page.close"].tap()
        XCTAssertTrue(card.waitForExistence(timeout: 5), "and closing it is back in the chat")
    }

    @MainActor
    func testAConversationsPicturesAndFilesAreOnOnePage() {
        // The coordinator's conversation has three sketches in an answer.
        let app = launch(["-myco-route", "agent:cloud-lead"])
        let more = app.buttons["conversation.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 20))
        more.tap()
        app.buttons["Files and apps"].tap()
        let message = app.descendants(matching: .any).matching(identifier: "files.message").firstMatch
        XCTAssertTrue(message.waitForExistence(timeout: 10), "each message with files, with who sent it")
        XCTAssertTrue(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "协调者 · ")).firstMatch.exists)
        snap("chat-files")
        app.buttons["Done"].tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
    }

    @MainActor
    func testWhatAConversationKeepsAtHandIsAboveIt() {
        // The coordinator's conversation keeps the repository and the
        // first decision pinned.
        let app = launch(["-myco-route", "agent:cloud-lead"])
        let message = app.buttons["pin.message"]
        XCTAssertTrue(message.waitForExistence(timeout: 20), "the pins are above the conversation")
        XCTAssertTrue(app.buttons["pin.link"].exists)
        snap("pins")
        message.tap()
        XCTAssertTrue(app.staticTexts["定了：底部三个 Tab（**聊天、项目、会话**）。".replacingOccurrences(of: "**", with: "")].exists
            || app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", "定了")).firstMatch.exists, "a tap goes to the message")
        // Pinning an address from the menu.
        app.buttons["conversation.more"].tap()
        app.buttons["Pin an address"].tap()
        let address = app.textFields["pin.address"]
        XCTAssertTrue(address.waitForExistence(timeout: 5))
        address.tap()
        address.typeText("https://example.com/plan")
        app.textFields["pin.title"].tap()
        app.textFields["pin.title"].typeText("Plan")
        app.buttons["pin.save"].tap()
        let added = app.buttons.matching(NSPredicate(format: "label == %@", "Pinned: Plan")).firstMatch
        XCTAssertTrue(added.waitForExistence(timeout: 10), "it joins the strip")
        // A long press takes it away.
        added.press(forDuration: 1.0)
        app.buttons["Unpin"].tap()
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: added)
        waitForExpectations(timeout: 10)
    }

    @MainActor
    func testAConversationHasABackgroundOfItsOwn() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f"])
        let more = app.buttons["conversation.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 20))
        more.tap()
        app.buttons["Chat background"].tap()
        let follow = app.switches["background.follow"]
        XCTAssertTrue(follow.waitForExistence(timeout: 5))
        if (follow.value as? String) == "1" { follow.switches.firstMatch.exists ? follow.switches.firstMatch.tap() : follow.tap() }
        app.buttons["Mint"].tap()
        snap("background-sheet")
        app.buttons["background.done"].tap()
        XCTAssertTrue(more.waitForExistence(timeout: 5))
        snap("background-on")
        // Back to the default.
        more.tap()
        app.buttons["Chat background"].tap()
        XCTAssertTrue(follow.waitForExistence(timeout: 5))
        XCTAssertEqual(follow.value as? String, "0", "it has its own")
        follow.switches.firstMatch.exists ? follow.switches.firstMatch.tap() : follow.tap()
        app.buttons["background.done"].tap()
    }

    @MainActor
    func testAConversationIsExportedAsAFile() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f"])
        let more = app.buttons["conversation.more"]
        XCTAssertTrue(more.waitForExistence(timeout: 20))
        more.tap()
        let entry = app.buttons["Export the conversation"]
        XCTAssertTrue(entry.waitForExistence(timeout: 5))
        entry.tap()
        let submit = app.buttons["export.submit"]
        XCTAssertTrue(submit.waitForExistence(timeout: 5))
        XCTAssertTrue(app.switches["export.steps"].exists, "the agents' steps can go along")
        snap("export-sheet")
        submit.tap()
        // Written, and handed to the system's share sheet, which covers
        // the page until it is closed.
        sleep(3)
        snap("export-share")
        let close = app.buttons.matching(NSPredicate(format: "identifier == %@ OR label == %@", "header.closeButton", "Close")).firstMatch
        if close.waitForExistence(timeout: 5) { close.tap() }
        let done = app.staticTexts["export.done"]
        XCTAssertTrue(done.waitForExistence(timeout: 10), "what was written is said")
        XCTAssertTrue(done.label.contains("Exported 2 messages"), done.label)
        XCTAssertTrue(done.label.hasSuffix(".md"), done.label)
    }

    @MainActor
    func testWhatAgentsHandEachOtherIsACardThatOpensTheirExchange() {
        let app = launch(["-myco-route", "agent:studio-codex-7f3a"])
        // The coordinator's task is not a message in my conversation with
        // the member: it is a card that says who gave what and how it stands.
        let card = app.buttons["handoff.d1"]
        XCTAssertTrue(card.waitForExistence(timeout: 20), "the coordinator's task is a handoff card")
        XCTAssertTrue(card.label.contains("设计 Hub 的推送接口"), card.label)
        XCTAssertTrue(card.label.contains("Working"), card.label)
        XCTAssertFalse(app.buttons["steps.summary"].firstMatch.exists, "how it is worked on is not part of my conversation with it")
        XCTAssertTrue(app.descendants(matching: .any)["composer.input"].exists, "my conversation with it has its input")
        snap("member-handoff")
        card.tap()

        // Their whole exchange, to read: what was asked, and how it is
        // being worked on. What it reported sits in its run where it came:
        // after the step made before it, never under what it did later.
        XCTAssertTrue(app.descendants(matching: .any)["exchange.title"].waitForExistence(timeout: 10), "the card opens their exchange")
        let first = app.staticTexts["看了现有的唤醒方式：webhook、GitHub、Claude 三种。"]
        let newest = app.staticTexts["正在写中转服务的设计。"]
        XCTAssertTrue(first.waitForExistence(timeout: 15), "its updates show while it works")
        XCTAssertTrue(newest.exists)
        let summaries = app.buttons.matching(identifier: "steps.summary")
        XCTAssertGreaterThanOrEqual(summaries.count, 2, "its steps are in more than one run of steps")
        XCTAssertLessThan(summaries.element(boundBy: 0).frame.minY, first.frame.minY, "the first steps are above its first update")
        XCTAssertGreaterThan(summaries.element(boundBy: summaries.count - 1).frame.minY, first.frame.minY, "and later steps are below it")
        XCTAssertFalse(app.descendants(matching: .any)["composer.input"].exists, "nothing is written into their exchange")
        snap("exchange")
        swipeBack(app)
        XCTAssertTrue(card.waitForExistence(timeout: 5), "back leads to my conversation with the member")
    }

    @MainActor
    func testAProjectShowsWhatWasHandedOutAndWhatCameBack() {
        let app = launch(["-myco-route", "project:myco-ios"])
        // Work the coordinator gave the tester, handed back: the card says
        // so, with the first line of what came back.
        let done = app.buttons["handoff.d3"]
        XCTAssertTrue(done.waitForExistence(timeout: 20), "what was handed out is a card")
        XCTAssertTrue(done.label.contains("Handed back"), done.label)
        XCTAssertTrue(app.buttons["handoff.d1"].exists)
        snap("project-handoffs")
    }
    @MainActor
    func testAnOpenPlanFoldsAgainAndLeavesTheChatInSight() {
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-forget-closed-plans", "YES"])
        let plan = app.buttons["work.plan"]
        XCTAssertTrue(plan.waitForExistence(timeout: 20))
        let steps = app.descendants(matching: .any)["work.plan.items"]
        XCTAssertFalse(steps.exists)
        plan.tap()
        XCTAssertTrue(steps.waitForExistence(timeout: 5), "a tap shows every step")
        XCTAssertLessThanOrEqual(steps.frame.height, 221, "the open plan grew past its height")
        XCTAssertLessThan(steps.frame.maxY, app.windows.firstMatch.frame.height / 2, "the open plan covers the chat")
        snap("plan-open")
        plan.tap()
        XCTAssertTrue(steps.waitForNonExistence(timeout: 5), "a second tap on the bar folds it")
        plan.tap()
        XCTAssertTrue(steps.waitForExistence(timeout: 5))
        steps.tap()
        XCTAssertTrue(steps.waitForNonExistence(timeout: 5), "a tap on the steps folds it")
        XCTAssertTrue(plan.exists, "folding is not hiding")
    }

    @MainActor
    func testAClosedPlanStaysClosedWhenTheChatIsOpenedAgain() {
        // The notes helper's plan is still going: pinned above the chat.
        let app = launch(["-myco-route", "agent:studio-claude-c41f", "-myco-forget-closed-plans", "YES"])
        let plan = app.buttons["work.plan"]
        XCTAssertTrue(plan.waitForExistence(timeout: 20))
        app.buttons["work.plan.close"].tap()
        XCTAssertTrue(plan.waitForNonExistence(timeout: 5))
        // Out (the back button) and back in: still closed.
        app.navigationBars.buttons.element(boundBy: 0).tap()
        let row = app.buttons["chat.agent:studio-claude-c41f"]
        XCTAssertTrue(row.waitForExistence(timeout: 10))
        row.tap()
        XCTAssertTrue(app.descendants(matching: .any)["composer.input"].waitForExistence(timeout: 10))
        XCTAssertFalse(plan.waitForExistence(timeout: 3), "the closed plan came back")
        app.terminate()
        // And after the app is opened again.
        let again = launch(["-myco-route", "agent:studio-claude-c41f"])
        XCTAssertTrue(again.descendants(matching: .any)["composer.input"].waitForExistence(timeout: 20))
        XCTAssertFalse(again.buttons["work.plan"].waitForExistence(timeout: 3), "the closed plan came back after a restart")
    }

    @MainActor
    func testTheWorkspacesOwnMessagesAreCards() {
        // A goal's round and how it ended, a workflow's step and its end:
        // cards in the app's language, not the hub's text.
        for language in ["en", "zh"] {
            let app = launch(["-myco-start", "cards", "-myco-route", "agent:vps-codex-90aa"], language: language)
            let note = app.descendants(matching: .any)["workflow.note"]
            XCTAssertTrue(note.waitForExistence(timeout: 20), app.debugDescription)
            XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "运行 run_demo")).firstMatch.exists, "not the hub's text")
            // Its steps fold; the one that did not go well is counted.
            let steps = app.buttons["workflow.note.steps"]
            XCTAssertTrue(steps.exists)
            XCTAssertTrue(steps.label.contains(language == "en" ? "1 did not go well" : "1 步没顺利完成"), steps.label)
            steps.tap()
            XCTAssertTrue(app.staticTexts["超时了"].waitForExistence(timeout: 5))
            snap("cards-workflow-\(language)")
            // Further up: the step it gave, and the goal.
            for _ in 0..<4 where !app.descendants(matching: .any)["goal.turn"].isHittable { app.swipeDown() }
            XCTAssertTrue(app.descendants(matching: .any)["workflow.step"].exists)
            XCTAssertTrue(app.descendants(matching: .any)["goal.note"].exists)
            let turn = app.descendants(matching: .any)["goal.turn"]
            XCTAssertTrue(turn.exists)
            XCTAssertTrue(app.staticTexts[language == "en" ? "Done when" : "完成标准"].exists)
            XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Goal turn")).firstMatch.exists, "not the hub's text")
            // The agent's instructions stay folded until asked for.
            XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Advance this goal")).firstMatch.exists)
            app.buttons["goal.turn.more"].tap()
            XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Advance this goal")).firstMatch.waitForExistence(timeout: 5))
            snap("cards-goal-\(language)")
            app.terminate()
        }
    }

    @MainActor
    func testAWakeupAndAnAutomationAreCards() {
        // A task one of its own wakeups sent it, and one my automation sent
        // in my name: cards that say which, as on the desktop, not the
        // hub's text for the agent.
        let app = launch(["-myco-start", "cards", "-myco-route", "agent:vps-codex-90aa"], language: "zh")
        XCTAssertTrue(app.descendants(matching: .any)["workflow.note"].waitForExistence(timeout: 20), app.debugDescription)
        let wake = app.descendants(matching: .any)["wake.task"]
        for _ in 0..<8 where !wake.isHittable { app.swipeDown() }
        XCTAssertTrue(wake.exists, "the wakeup is a card")
        bringToMiddle(app.buttons["wake.task.more"], in: app)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "白天巡检磁盘")).firstMatch.exists, "named")
        XCTAssertTrue(app.staticTexts["wake.task.unchanged"].exists, "the stub reads as the same as last time")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "第 12 次触发")).firstMatch.exists)
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Wakeup wak_demo")).firstMatch.exists, "not the hub's text")
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Scheduled by itself")).firstMatch.exists, "its footer folded")
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "回复 ")).firstMatch.exists, "its answer is to no one")
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "磁盘用量 76%")).firstMatch.exists, "its answer under it")
        snap("cards-wake")
        app.buttons["wake.task.more"].tap()
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label BEGINSWITH %@", "Scheduled by itself")).firstMatch.waitForExistence(timeout: 5))
        // The automation, further up: its name and when, and a way to it.
        let auto = app.descendants(matching: .any)["automation.task"]
        for _ in 0..<6 where !auto.isHittable { app.swipeDown() }
        XCTAssertTrue(auto.exists, "the automation's task is a card")
        bringToMiddle(app.buttons["automation.task.open"], in: app)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "每天早上汇总")).firstMatch.waitForExistence(timeout: 10))
        snap("cards-automation")
        app.buttons["automation.task.open"].tap()
        XCTAssertTrue(app.navigationBars["自动化"].waitForExistence(timeout: 5), "it opens the automations")
    }

    @MainActor
    func testAnAgentsOwnNameInAMessageIsItsNameAndOpensItsChat() {
        // As on the desktop: "studio-codex-7f3a" in an answer reads as 后端工程师,
        // a link to its chat.
        let app = launch(["-myco-start", "cards", "-myco-route", "agent:vps-codex-90aa"], language: "zh")
        XCTAssertTrue(app.descendants(matching: .any)["workflow.note"].waitForExistence(timeout: 20), app.debugDescription)
        let said = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "要紧的是 #812")).firstMatch
        for _ in 0..<8 where !said.isHittable { app.swipeDown() }
        XCTAssertTrue(said.exists, "the answer is there")
        XCTAssertTrue(said.label.contains("转给 后端工程师 看了"), said.label)
        XCTAssertFalse(said.label.contains("studio-codex-7f3a"), "not its own name")
        bringToMiddle(said, in: app)
        snap("agent-name-link")
        let link = app.links["后端工程师"].firstMatch
        XCTAssertTrue(link.waitForExistence(timeout: 5), app.debugDescription)
        link.tap()
        let title = app.buttons["conversation.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        XCTAssertTrue(NSPredicate(format: "label CONTAINS %@", "后端工程师").evaluate(with: title)
                      || app.navigationBars.staticTexts["后端工程师"].waitForExistence(timeout: 5), "its chat is open")
    }

    @MainActor
    func testAnAgentsNameInAChatOpensItsChatOverThisOneAndItsOwnNameStays() {
        // In 运维's chat: its own name goes nowhere; another's opens that
        // chat over this one, and back leads back here, then to the chats.
        let app = launch(["-myco-start", "cards", "-myco-route", "agent:vps-codex-90aa"], language: "zh")
        let title = app.buttons["conversation.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 20))
        let own = app.links["运维"].firstMatch
        XCTAssertTrue(own.waitForExistence(timeout: 20), app.debugDescription)
        bringToMiddle(own, in: app)
        own.tap()
        // (nothing opened over it: two steps back below reach the chats)
        sleep(1)
        XCTAssertTrue(title.label.contains("运维"), title.label)
        let other = app.links["后端工程师"].firstMatch
        for _ in 0..<8 where !other.isHittable { app.swipeDown() }
        bringToMiddle(other, in: app)
        other.tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "后端工程师"), evaluatedWith: title)
        waitForExpectations(timeout: 5)
        app.buttons["BackButton"].tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "运维"), evaluatedWith: title)
        waitForExpectations(timeout: 5)
        app.buttons["BackButton"].tap()
        XCTAssertTrue(app.buttons["chat.agent:vps-codex-90aa"].waitForExistence(timeout: 5), "then the chats")
    }

    @MainActor
    func testAnAgentsNameInShroomsSheetClosesItAndOpensThatChat() {
        // myco-ai/myco#45: a link in Shroom's sheet opened the chat under
        // the sheet, out of sight. The sheet makes way now; its own name
        // keeps it where it is.
        let app = launch(["-myco-start", "cards", "-myco-route", "sheet:superagent:vps-codex-90aa"], language: "zh")
        let close = app.buttons["superagent.close"]
        XCTAssertTrue(close.waitForExistence(timeout: 20))
        let title = app.buttons["conversation.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 20))
        let own = app.links["运维"].firstMatch
        XCTAssertTrue(own.waitForExistence(timeout: 20), app.debugDescription)
        bringToMiddle(own, in: app)
        own.tap()
        XCTAssertFalse(close.waitForNonExistence(timeout: 2), "its own name: the sheet stays")
        XCTAssertTrue(title.label.contains("运维"), title.label)
        let other = app.links["后端工程师"].firstMatch
        for _ in 0..<8 where !other.isHittable { app.swipeDown() }
        bringToMiddle(other, in: app)
        other.tap()
        XCTAssertTrue(close.waitForNonExistence(timeout: 5), "the sheet makes way")
        expectation(for: NSPredicate(format: "label CONTAINS %@", "后端工程师"), evaluatedWith: title)
        waitForExpectations(timeout: 5)
        app.buttons["BackButton"].tap()
        XCTAssertTrue(app.buttons["chat.agent:studio-codex-7f3a"].waitForExistence(timeout: 5), "back: the chats it was opened over")
    }

    @MainActor
    func testAnAgentsNameInAProjectsChatOpensItInTheProjectsTab() {
        // From a project: 后端工程师 names 运维; 运维's chat opens over it in
        // the projects tab, and back leads back the same way.
        let app = launch(["-myco-start", "cards", "-myco-route", "project:myco-ios"], language: "zh")
        let member = app.buttons["strip.studio-codex-7f3a"]
        XCTAssertTrue(member.waitForExistence(timeout: 20))
        member.tap()
        let title = app.buttons["conversation.title"]
        XCTAssertTrue(title.waitForExistence(timeout: 5))
        XCTAssertTrue(title.label.contains("后端工程师"), title.label)
        let link = app.links["运维"].firstMatch
        XCTAssertTrue(link.waitForExistence(timeout: 20), app.debugDescription)
        bringToMiddle(link, in: app)
        link.tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "运维"), evaluatedWith: title)
        waitForExpectations(timeout: 5)
        // (in the projects tab: back leads to 后端工程师, then the project)
        app.buttons["BackButton"].tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "后端工程师"), evaluatedWith: title)
        waitForExpectations(timeout: 5)
        app.buttons["BackButton"].tap()
        XCTAssertTrue(member.waitForExistence(timeout: 5), "then the project")
    }

    @MainActor
    func testACloudAgentsCardSaysWhichAccountItRunsOn() {
        for appearance in ["light", "dark"] {
            let app = launch(["-myco-route", "member:cloud-lead"], language: "zh", appearance: appearance)
            // Where it runs, as the desktop's card says it: the service and
            // the account it is signed in with.
            let place = app.descendants(matching: .any)["member.where"]
            XCTAssertTrue(place.waitForExistence(timeout: 15))
            XCTAssertTrue(place.label.contains("云端（claude.ai · alice@example.com）"), place.label)
            XCTAssertTrue(app.descendants(matching: .any)["member.runs"].firstMatch.label.contains("Claude Code"))
            snap("member-cloud-\(appearance)")

            // The rest is folded, as on the desktop.
            app.swipeUp()
            let details = app.buttons["member.details"]
            for _ in 0..<3 where !details.isHittable { app.swipeUp() }
            details.tap()
            let link = app.buttons["member.session.link"]
            for _ in 0..<3 where !(link.exists && link.isHittable) { app.swipeUp() }
            XCTAssertTrue(link.isHittable, "its claude.ai session is a tap away")
            XCTAssertTrue(app.descendants(matching: .any)["member.name"].firstMatch.label.contains("cloud-lead"))
            snap("member-details-\(appearance)")
            app.terminate()
        }
    }

    /// Glenn's card: eight tasks left open, each with its own 标记完成.
    /// One button closes them all, asked first.
    @MainActor
    func testAllOpenWorkIsMarkedDoneAtOnce() {
        let app = launch(["-myco-route", "member:studio-codex-7f3a", "-myco-open-work", "studio-codex-7f3a"], language: "zh")
        let all = app.buttons["member.current.allDone"]
        XCTAssertTrue(all.waitForExistence(timeout: 15), app.debugDescription)
        for _ in 0..<6 where !all.isHittable { app.swipeUp() }
        // (the demo's own open task besides the three)
        XCTAssertTrue(all.label.contains("全部标记完成（"), all.label)
        snap("member-open-work")
        all.tap()
        let confirm = app.buttons["全部标记完成"].firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5), "it asks first")
        confirm.tap()
        let gone = NSPredicate(format: "exists == false")
        expectation(for: gone, evaluatedWith: app.buttons["member.current.done"].firstMatch)
        waitForExpectations(timeout: 10)
        XCTAssertFalse(all.exists, "nothing left to close")
    }

    @MainActor
    func testEveryQuestionThatWaitsCanBeAnsweredFromItsBox() {
        // Two questions wait on me at once, on two tasks: both boxes'
        // choices can be tapped, not only the newest's, and a choice
        // answers its own question; the other still waits.
        let app = launch(["-myco-questions", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh")
        let boxes = app.descendants(matching: .any).matching(identifier: "ask")
        XCTAssertTrue(boxes.firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        func option(_ part: String) -> XCUIElement {
            app.buttons.matching(identifier: "ask.option").matching(NSPredicate(format: "label CONTAINS %@", part)).firstMatch
        }
        let older = option("小集"), newer = option("群里")
        XCTAssertTrue(older.waitForExistence(timeout: 10))
        XCTAssertTrue(newer.exists)
        XCTAssertEqual(boxes.count, 2)
        XCTAssertTrue(older.isEnabled, "the older question's choices can be tapped too")
        XCTAssertTrue(newer.isEnabled)
        // Big enough for a finger, and two questions in a row kept apart.
        XCTAssertGreaterThanOrEqual(older.frame.height, 44, "a choice is big enough to tap")
        let frames = (0..<boxes.count).map { boxes.element(boundBy: $0).frame }.sorted { $0.minY < $1.minY }
        XCTAssertGreaterThanOrEqual(frames[1].minY - frames[0].maxY, 12, "two questions in a row are kept apart")
        snap("questions-two-open")
        older.tap()
        // Answered: its box says it asked; the newer one still waits.
        let settled = NSPredicate(format: "isEnabled == false")
        expectation(for: settled, evaluatedWith: option("小集"))
        waitForExpectations(timeout: 10)
        XCTAssertTrue(option("群里").isEnabled, "the other question still waits")
        XCTAssertTrue(app.staticTexts["问过你"].exists, "the answered one says it asked")
        let input = app.descendants(matching: .any)["composer.input"]
        XCTAssertFalse((input.value as? String ?? "").contains("小集"), "a choice is sent, not left in the input")
        snap("questions-one-answered")
        option("群里").tap()
        expectation(for: settled, evaluatedWith: option("群里"))
        waitForExpectations(timeout: 10)
    }

    @MainActor
    func testAQuestionAfterALongRunOfStepsCanBeAnswered() {
        // The agent asks after many steps: its task is older than the page
        // read, and the question's choices can still be tapped.
        let app = launch(["-myco-long-question", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh")
        let short = app.buttons.matching(identifier: "ask.option").matching(NSPredicate(format: "label CONTAINS %@", "短版")).firstMatch
        XCTAssertTrue(short.waitForExistence(timeout: 30), app.debugDescription)
        expectation(for: NSPredicate(format: "isEnabled == true"), evaluatedWith: short)
        waitForExpectations(timeout: 10)
        // The one it asked just before (taken back) sits right above: kept
        // apart from it, and only the newer one waits.
        let boxes = app.descendants(matching: .any).matching(identifier: "ask")
        XCTAssertEqual(boxes.count, 2)
        let frames = (0..<boxes.count).map { boxes.element(boundBy: $0).frame }.sorted { $0.minY < $1.minY }
        XCTAssertGreaterThanOrEqual(frames[1].minY - frames[0].maxY, 12, "two questions in a row are kept apart")
        // (nothing waits on the earlier one any more: a choice of it would
        // go as a new message, and it says so)
        XCTAssertTrue(app.descendants(matching: .any)["ask.late"].exists)
        snap("question-after-long-run")
        short.tap()
        expectation(for: NSPredicate(format: "isEnabled == false"), evaluatedWith: short)
        waitForExpectations(timeout: 10)
        // The earlier one, chosen now: a new message that says what it answers.
        let formal = app.buttons.matching(identifier: "ask.option").matching(NSPredicate(format: "label CONTAINS %@", "正式")).firstMatch
        XCTAssertTrue(formal.isEnabled)
        formal.tap()
        // (said first: a tap while scrolling past sends nothing)
        let send = app.buttons["ask.late.send"].firstMatch
        XCTAssertTrue(send.waitForExistence(timeout: 5), app.debugDescription)
        send.tap()
        XCTAssertTrue(app.descendants(matching: .any)["ask.lateSent"].waitForExistence(timeout: 15), app.debugDescription)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "回答你之前问的")).firstMatch.waitForExistence(timeout: 10))
        snap("question-answered-late")
    }

    @MainActor
    func testTheLineAboutWorkFromElsewhereCanBeClosed() {
        // It holds three tasks another agent gave it: the two worth a look
        // (one gone quiet, one waiting on an answer) are said at the foot of
        // the chat, with an × that puts the line away.
        let app = launch(["-myco-elsewhere", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh")
        let line = app.descendants(matching: .any)["conversation.elsewhere"]
        XCTAssertTrue(line.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "2 条别处来的任务")).firstMatch.exists)
        let close = app.buttons["notice.close"]
        XCTAssertTrue(close.exists)
        XCTAssertEqual(close.label, "关闭")
        snap("elsewhere-line")
        close.tap()
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: line)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(app.descendants(matching: .any)["composer.input"].exists, "the input stays")
        // All three are in the ⋯ menu (the one that simply goes on too).
        app.buttons["conversation.more"].tap()
        XCTAssertTrue(app.buttons["menu.elsewhere"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.buttons["menu.elsewhere"].label.contains("别处来的任务（3）"), app.buttons["menu.elsewhere"].label)
    }

    @MainActor
    func testWhatItPushesForwardIsAboveTheChatAndAStepIsApprovedThere() {
        // 翻译 pushes two things forward: one waits for my OK. The bar
        // above the chat says how many and where each stands.
        let app = launch(["-myco-tracks", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh")
        let bar = app.buttons["tracks.bar"]
        XCTAssertTrue(bar.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertTrue(bar.label.contains("推进中 2 件"), bar.label)
        XCTAssertTrue(bar.label.contains("等你审批：确认文案"), bar.label)
        XCTAssertTrue(bar.label.contains("2 步同时进行：画图、写结论"), bar.label)
        snap("tracks-bar")
        bar.tap()
        // Opened: the one that waits for me is open, its steps under it.
        let approve = app.buttons["track.approve"]
        XCTAssertTrue(approve.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertEqual(app.buttons.matching(identifier: "track.row").count, 2)
        XCTAssertTrue(app.buttons["track.link"].exists, "what to look at")
        snap("tracks-sheet")
        // 要改 asks what to change; cancelled, 通过 is back.
        app.buttons["track.change"].tap()
        XCTAssertTrue(app.textFields["track.change.note"].waitForExistence(timeout: 5) || app.textViews["track.change.note"].exists)
        XCTAssertFalse(app.buttons["track.change.send"].isEnabled, "nothing written yet")
        app.buttons["取消"].firstMatch.tap()
        XCTAssertTrue(approve.waitForExistence(timeout: 5))
        approve.tap()
        // Approved: the next step is in hand, and nothing waits for me.
        expectation(for: NSPredicate(format: "exists == false"), evaluatedWith: approve)
        waitForExpectations(timeout: 10)
        XCTAssertTrue(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "你通过")).firstMatch.waitForExistence(timeout: 10))
        // The other one put away: it carries on, and can be put back.
        let rows = app.buttons.matching(identifier: "track.more")
        XCTAssertEqual(rows.count, 2)
        rows.element(boundBy: 1).tap()
        app.buttons["track.putAway"].firstMatch.tap()
        XCTAssertTrue(app.buttons["track.putBack"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.staticTexts["收走了 1 件，还在推进"].exists)
        snap("tracks-put-away")
        app.buttons["完成"].tap()
        expectation(for: NSPredicate(format: "label CONTAINS %@", "推进中 1 件"), evaluatedWith: bar)
        waitForExpectations(timeout: 10)
    }

    @MainActor
    func testTheSuperagentButtonCountsOnlyItsOwnRequests() {
        // Another agent asks for a secret and a command: that waits on the
        // workbench, not on the superagent's button (it has none of its own).
        let app = launch(["-myco-secrets", "YES", "-myco-route", "tab:chats"])
        let orb = app.buttons["chrome.superagent"]
        XCTAssertTrue(orb.waitForExistence(timeout: 20))
        // (the requests are read with the workspace: give them a moment)
        sleep(3)
        XCTAssertEqual(orb.value as? String ?? "", "", "nothing of its own waits")
    }

    @MainActor
    func testASecretIsEnteredHereAndACommandIsAllowed() {
        // An agent's question, its secret request and a command outside
        // what a secret allows: boxes in its conversation, alike. The
        // request says who asks, the name, why, the commands (one is left
        // out here) and the computer; 保存 seals what was typed here, and
        // the box becomes a receipt with what the workspace allows. Then
        // 一直允许 on the command.
        let app = launch(["-myco-secrets", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh")
        let boxes = app.descendants(matching: .any).matching(identifier: "secret.box")
        XCTAssertTrue(boxes.firstMatch.waitForExistence(timeout: 30), app.debugDescription)
        XCTAssertEqual(boxes.count, 2)
        XCTAssertTrue(app.descendants(matching: .any)["ask"].exists, "its question, in the same kind of box")
        func text(_ part: String) -> XCUIElement {
            app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", part)).firstMatch
        }
        XCTAssertTrue(text("评测用哪个数据集").exists)
        XCTAssertTrue(text("需要你填入密钥").exists)
        XCTAssertTrue(text("翻译 请求使用密钥").exists, app.debugDescription)
        XCTAssertTrue(text("OPENAI_API_KEY").exists)
        XCTAssertTrue(text("跑评测脚本要调模型接口").exists)
        XCTAssertTrue(app.descendants(matching: .any)["secret.computer"].exists)
        XCTAssertTrue(text("接收密钥指纹 CB32 31AD 404F 75F3 22E9").exists)
        XCTAssertTrue(text("想用密钥「GITHUB_TOKEN」运行这条命令").exists)
        XCTAssertTrue(text("curl https://api.github.com/user").exists)
        XCTAssertTrue(app.buttons["secret.deny"].exists)
        XCTAssertTrue(app.buttons["secret.once"].exists)
        let save = app.buttons["secret.save"]
        XCTAssertTrue(app.buttons["secret.refuse"].exists)
        XCTAssertFalse(save.isEnabled, "nothing typed yet")
        snap("secret-command-light")
        showQuestionAbove(app)
        snap("secret-light")
        // (back to the end, still)
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.6))
            .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)))
        sleep(2)

        // One of the two commands, and a value that is not shown.
        app.buttons.matching(identifier: "secret.command").element(boundBy: 0).tap()
        let field = app.secureTextFields["secret.value"]
        XCTAssertTrue(field.exists)
        field.tap()
        field.typeText("sk-test-123")
        XCTAssertFalse((field.value as? String ?? "").contains("sk-test"), "what is typed is not shown")
        save.tap()
        let receipt = app.descendants(matching: .any).matching(identifier: "ask.receipt").firstMatch
        XCTAssertTrue(receipt.waitForExistence(timeout: 10))
        XCTAssertTrue(text("已加密保存「OPENAI_API_KEY」，可用于：make bench").exists, "what the workspace allows")
        XCTAssertFalse(text("sk-test").exists)

        app.buttons["secret.always"].tap()
        XCTAssertTrue(text("一直允许用「GITHUB_TOKEN」运行").waitForExistence(timeout: 10))
        XCTAssertEqual(app.descendants(matching: .any).matching(identifier: "ask.receipt").count, 2)
        snap("secret-done")

        // The same, dark.
        app.terminate()
        let dark = launch(["-myco-secrets", "YES", "-myco-route", "agent:studio-codex-e07b"], language: "zh", appearance: "dark")
        XCTAssertTrue(dark.descendants(matching: .any).matching(identifier: "secret.box").firstMatch.waitForExistence(timeout: 30))
        snap("secret-command-dark")
        showQuestionAbove(dark)
        snap("secret-dark")
    }

    /// Scrolls back, a little at a time, until the top of the question's
    /// box shows under the bar: the secret's box below it shows whole.
    @MainActor
    private func showQuestionAbove(_ app: XCUIApplication) {
        let ask = app.descendants(matching: .any)["ask"]
        let from = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.45))
        for _ in 0..<16 where !(ask.exists && ask.frame.minY > 100) {
            from.press(forDuration: 0.1, thenDragTo: from.withOffset(CGVector(dx: 0, dy: 45)), withVelocity: .slow, thenHoldForDuration: 0.3)
        }
    }

    @MainActor
    func testWakeupsAreSeenAndManagedHere() {
        // Its wakeups, as on the desktop: the list from the conversation's
        // menu, each one's runs, adding, editing, pausing, running now and
        // removing; and 管理 on a wakeup's card opens them.
        let app = launch(["-myco-start", "cards", "-myco-route", "agent:vps-codex-90aa"], language: "zh")
        XCTAssertTrue(app.descendants(matching: .any)["workflow.note"].waitForExistence(timeout: 20), app.debugDescription)
        app.buttons["conversation.more"].tap()
        let item = app.buttons["menu.wakes"].exists ? app.buttons["menu.wakes"] : app.buttons["定时唤醒"]
        XCTAssertTrue(item.waitForExistence(timeout: 5))
        item.tap()
        XCTAssertTrue(app.navigationBars["定时唤醒"].waitForExistence(timeout: 5))
        let rows = app.descendants(matching: .any).matching(identifier: "wakes.row")
        XCTAssertTrue(rows.firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertEqual(rows.count, 2)
        func text(_ part: String) -> XCUIElement {
            app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", part)).firstMatch
        }
        XCTAssertTrue(text("白天巡检磁盘").exists)
        XCTAssertTrue(text("每 6 小时（第 0 分）").exists, "how often, in words")
        XCTAssertTrue(text("上次").exists, "how it last went")
        XCTAssertTrue(text("CI 挂了就看").exists)
        XCTAssertTrue(text("已暂停").exists, "the condition is paused")
        XCTAssertTrue(text("每 5 分钟检查条件").exists)
        XCTAssertTrue(app.descendants(matching: .any)["wakes.policy"].exists, "whether it may set its own")
        snap("wakes-list")

        // Its runs, from tapping it; and from there, changing it.
        text("白天巡检磁盘").tap()
        let runs = app.descendants(matching: .any).matching(identifier: "wake.run.row")
        XCTAssertTrue(runs.firstMatch.waitForExistence(timeout: 10))
        XCTAssertEqual(runs.count, 3)
        XCTAssertTrue(text("已推迟：等它忙完").exists)
        snap("wakes-runs")
        app.buttons["wake.runs.edit"].tap()
        XCTAssertTrue(app.navigationBars["编辑定时唤醒"].waitForExistence(timeout: 5))
        XCTAssertTrue(app.descendants(matching: .any)["wake.mode"].exists)
        snap("wakes-edit")
        app.buttons["取消"].tap()
        XCTAssertTrue(app.navigationBars["定时唤醒"].waitForExistence(timeout: 5))

        // A new one, in half an hour.
        app.buttons["wakes.add"].tap()
        XCTAssertTrue(app.navigationBars["添加定时唤醒"].waitForExistence(timeout: 5))
        XCTAssertFalse(app.buttons["wake.save"].isEnabled, "nothing to say yet")
        app.textFields["wake.name"].tap()
        app.textFields["wake.name"].typeText("看 PR")
        let note = app.textViews["wake.note"].exists ? app.textViews["wake.note"] : app.textFields["wake.note"]
        note.tap()
        note.typeText("看一下 PR 有没有新评论")
        XCTAssertTrue(text("将在 ").exists, "when it will wake")
        snap("wakes-add")
        app.buttons["wake.save"].tap()
        XCTAssertTrue(app.navigationBars["定时唤醒"].waitForExistence(timeout: 5))
        XCTAssertTrue(text("看 PR").waitForExistence(timeout: 10))
        XCTAssertEqual(rows.count, 3)

        // The paused one goes on.
        let ci = rows.element(boundBy: 1)
        ci.buttons["wake.menu"].tap()
        let toggle = app.buttons["wake.toggle"].exists ? app.buttons["wake.toggle"] : app.buttons["继续"]
        XCTAssertTrue(toggle.waitForExistence(timeout: 5))
        toggle.tap()
        XCTAssertTrue(ci.staticTexts["已启用"].waitForExistence(timeout: 10), "no longer paused")

        // The new one, removed.
        rows.element(boundBy: 2).swipeLeft()
        app.buttons["移除"].firstMatch.tap()
        let confirm = app.buttons["wakes.remove.confirm"].exists ? app.buttons["wakes.remove.confirm"].firstMatch : app.sheets.buttons["移除"].firstMatch
        XCTAssertTrue(confirm.waitForExistence(timeout: 5))
        confirm.tap()
        let gone = XCTNSPredicateExpectation(predicate: NSPredicate(format: "count == 2"), object: rows)
        XCTAssertEqual(XCTWaiter().wait(for: [gone], timeout: 10), .completed, "removed")

        // Woken now: a new task in the chat, by hand.
        rows.element(boundBy: 0).buttons["wake.run"].tap()
        sleep(2)
        app.buttons["wakes.close"].tap()
        XCTAssertTrue(text("白天巡检磁盘 · 手动").waitForExistence(timeout: 30), "the run is in the chat")
        let manage = app.buttons["wake.task.manage"].firstMatch
        bringToMiddle(manage, in: app)
        snap("wakes-card")
        manage.tap()
        XCTAssertTrue(app.navigationBars["定时唤醒"].waitForExistence(timeout: 5), "管理 opens its wakeups")
    }

    /// Drags the page, a little at a time, until `element` is in the
    /// middle of the screen: clear of the bars pinned at the top and of
    /// the input at the bottom.
    @MainActor
    private func bringToMiddle(_ element: XCUIElement, in app: XCUIApplication) {
        let height = app.frame.height
        for _ in 0..<8 {
            guard element.exists else { return }
            let y = element.frame.midY / height
            guard y < 0.4 || y > 0.65 else { return }
            let by = max(-0.3, min(0.3, 0.52 - y))
            app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
                .press(forDuration: 0.05, thenDragTo: app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5 + by)))
            sleep(1)
        }
    }

    @MainActor
    func testAnAnswerInStructuredPartsIsDrawnAsComponents() {
        // A myco-ui block, coloured code, a diagram's source and a picture
        // placed in the text, as the desktop draws them.
        let app = launch(["-myco-start", "rich", "-myco-route", "agent:vps-codex-90aa"])
        let block = app.descendants(matching: .any)["uiblock"]
        XCTAssertTrue(block.waitForExistence(timeout: 20), app.debugDescription)
        // (it opens at the end: up to the block)
        for _ in 0..<4 where !app.staticTexts["412"].isHittable { app.swipeDown() }
        XCTAssertTrue(app.staticTexts["发版检查"].exists, "the card's title")
        XCTAssertTrue(app.staticTexts["412"].exists, "a metric")
        XCTAssertTrue(app.staticTexts["签名"].exists, "a step")
        XCTAssertFalse(app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "\"type\"")).firstMatch.exists, "not its JSON")
        snap("rich-block")
        // The code and the diagram, further down.
        let code = app.descendants(matching: .any).matching(identifier: "code.block")
        XCTAssertGreaterThanOrEqual(code.count, 2, "the Swift and the diagram's source")
        XCTAssertTrue(app.staticTexts["Diagram (Mermaid)"].exists)
        // The picture is drawn where the text puts it, not listed again
        // below; the log still is.
        XCTAssertGreaterThanOrEqual(app.descendants(matching: .any).matching(identifier: "placed.picture").count, 2)
        XCTAssertEqual(app.buttons.matching(identifier: "attachment.picture").count, 0)
        app.swipeUp()
        snap("rich-code")
        // A video is a tile with its first frame, not a file row.
        let video = app.buttons["attachment.video"]
        for _ in 0..<4 where !video.isHittable { app.swipeUp() }
        XCTAssertTrue(video.exists, "the video is shown in place")
        snap("rich-video")
        // The block's button puts its words in the input.
        for _ in 0..<4 where !app.buttons.matching(identifier: "uiblock.button").firstMatch.isHittable { app.swipeDown() }
        let ship = app.buttons.matching(identifier: "uiblock.button").firstMatch
        XCTAssertTrue(ship.waitForExistence(timeout: 5))
        ship.tap()
        let input = app.descendants(matching: .any)["composer.input"]
        expectation(for: NSPredicate(format: "value CONTAINS %@", "发吧"), evaluatedWith: input)
        waitForExpectations(timeout: 5)
    }

    /// The whole seconds a "Time: n" line says.
    private func seconds(_ element: XCUIElement) -> Int {
        Int(element.label.replacingOccurrences(of: "Time: ", with: "")) ?? -1
    }

    @MainActor
    func testPublicMediaPlaysPausesSeeksAndStaysPublic() {
        // A page plays a publisher's public podcast through myco.media.url:
        // the feed read through the network bridge, the audio streamed by
        // the app over the phone's own network (this needs the internet).
        // MYCO_MEDIA_TRACK: a public audio address to play instead of the
        // feed's first episode (where the feed's host is not reachable
        // directly, as behind a desktop proxy whose DNS gives stand-in
        // addresses, which the stream refuses: "State: error 4"; see
        // ios/README.md).
        let track = ProcessInfo.processInfo.environment["MYCO_MEDIA_TRACK"].flatMap { $0.isEmpty ? nil : $0 }
        let app = launch(["-myco-start", "media", "-myco-route", "page:pg_media" + (track.map { "#track=" + $0 } ?? "")])
        let web = app.webViews.firstMatch
        func line(_ prefix: String) -> XCUIElement {
            web.staticTexts.matching(NSPredicate(format: "label BEGINSWITH %@", prefix)).firstMatch
        }
        let feed = line("Feed: "), state = line("State: "), time = line("Time: "), events = line("Events:")
        XCTAssertTrue(feed.waitForExistence(timeout: 20), web.debugDescription)
        expectation(for: NSPredicate(format: "label CONTAINS 'episodes' OR label CONTAINS 'failed'"), evaluatedWith: feed)
        waitForExpectations(timeout: 45)
        XCTAssertFalse(feed.label.contains("failed") || feed.label.contains("none"), feed.label)
        XCTAssertFalse(web.staticTexts["Note: no net-media"].exists, "the app says it streams media")
        // Play: it plays, and time goes on.
        web.buttons["Play"].tap()
        expectation(for: NSPredicate(format: "label == 'State: playing'"), evaluatedWith: state)
        waitForExpectations(timeout: 45)
        expectation(for: NSPredicate { _, _ in self.seconds(time) >= 3 }, evaluatedWith: nil)
        waitForExpectations(timeout: 30)
        snap("media-playing")
        // Pause: time stands still.
        web.buttons["Pause"].tap()
        expectation(for: NSPredicate(format: "label == 'State: pause'"), evaluatedWith: state)
        waitForExpectations(timeout: 10)
        XCTAssertEqual(state.label, "State: pause", events.label)
        let paused = seconds(time)
        Thread.sleep(forTimeInterval: 3)
        XCTAssertLessThanOrEqual(abs(seconds(time) - paused), 1, "paused: \(paused), now \(time.label); \(events.label)")
        // Play again: on from where it was.
        web.buttons["Play"].tap()
        expectation(for: NSPredicate { _, _ in self.seconds(time) >= paused + 2 }, evaluatedWith: nil)
        waitForExpectations(timeout: 45)
        // Seek far ahead (a range of the file): it plays from there.
        web.buttons["Seek 180"].tap()
        expectation(for: NSPredicate { _, _ in self.seconds(time) >= 182 }, evaluatedWith: nil)
        waitForExpectations(timeout: 45)
        XCTAssertTrue(["State: playing", "State: seeked"].contains(state.label), state.label + "; " + events.label)
        snap("media-seeked")
        // What the stream refuses: a private address, and what is not media.
        web.buttons["Try private"].tap()
        let refusedPrivate = line("Private: ")
        expectation(for: NSPredicate(format: "NOT (label CONTAINS 'not tried')"), evaluatedWith: refusedPrivate)
        waitForExpectations(timeout: 20)
        XCTAssertFalse(refusedPrivate.label.hasPrefix("Private: 2"), refusedPrivate.label)
        web.buttons["Try feed as media"].tap()
        let refusedType = line("Type: ")
        expectation(for: NSPredicate(format: "NOT (label CONTAINS 'not tried')"), evaluatedWith: refusedType)
        waitForExpectations(timeout: 30)
        XCTAssertFalse(refusedType.label.hasPrefix("Type: 2"), refusedType.label)
        snap("media-refused")
        // Closed while playing: it closes, and the app goes on.
        web.buttons["Play"].tap()
        app.buttons["page.close"].tap()
        XCTAssertTrue(app.buttons["page.close"].waitForNonExistence(timeout: 10))
        XCTAssertTrue(app.buttons["tab.chats"].waitForExistence(timeout: 10))
    }

    @MainActor
    func testTheWorldPodcastsAppPlaysAFeed() throws {
        // The official podcast app as built (its folder on the Mac, given
        // by MYCO_PODCAST_DIR): a public feed pasted into its search, an
        // episode played. Skipped where the folder is not given.
        guard let folder = ProcessInfo.processInfo.environment["MYCO_PODCAST_DIR"], !folder.isEmpty else {
            throw XCTSkip("MYCO_PODCAST_DIR is not set")
        }
        let app = launch(["-myco-page-dir", folder, "-myco-route", "page:pg_dir"])
        let web = app.webViews.firstMatch
        let search = web.textFields.firstMatch.exists ? web.textFields.firstMatch : web.searchFields.firstMatch
        XCTAssertTrue(web.waitForExistence(timeout: 20))
        _ = web.textFields.firstMatch.waitForExistence(timeout: 20) || web.searchFields.firstMatch.waitForExistence(timeout: 5)
        snap("podcast-open")
        let field = web.textFields.firstMatch.exists ? web.textFields.firstMatch : search
        field.tap()
        field.typeText("https://podcasts.files.bbci.co.uk/p02nq0gn.rss\n")
        Thread.sleep(forTimeInterval: 12)
        snap("podcast-feed")
        if let dir = ProcessInfo.processInfo.environment["MYCO_SHOTS_DIR"], !dir.isEmpty {
            try? web.debugDescription.write(to: URL(fileURLWithPath: dir).appendingPathComponent("podcast-feed.txt"), atomically: true, encoding: .utf8)
        }
    }

    @MainActor
    func testAPageLinkOpensWhereItPointsAndMovesWithinThePage() {
        // Opened from a link with a place in it: at that place, Chinese
        // and all, and the bridge gives the page its public address.
        var app = launch(["-myco-start", "links", "-myco-route", "page:pg_cinema#watch?source=src_1&movie=m42&line=线路一&episode=第3集"])
        var web = app.webViews.firstMatch
        XCTAssertTrue(web.staticTexts["Episode: 第3集 / 线路一"].waitForExistence(timeout: 20), web.debugDescription)
        XCTAssertTrue(web.staticTexts["URL: https://demo.myco.example/pages/pg_cinema"].waitForExistence(timeout: 10), "the public address, not the app's own")
        app.terminate()

        // From the chat: the card opens where its link points.
        app = launch(["-myco-start", "links", "-myco-route", "agent:vps-codex-90aa"])
        let card = app.buttons.matching(identifier: "page.card").firstMatch
        XCTAssertTrue(card.waitForExistence(timeout: 20))
        snap("page-link-card")
        card.tap()
        web = app.webViews.firstMatch
        XCTAssertTrue(web.staticTexts["Episode: 第1集 / 线路一"].waitForExistence(timeout: 20), web.debugDescription)
        XCTAssertTrue(web.staticTexts["Loads: 1"].exists)
        // A link in the page to another place in itself: the same document,
        // told by a hashchange.
        web.links["Next episode"].tap()
        XCTAssertTrue(web.staticTexts["Episode: 第2集 / 线路一"].waitForExistence(timeout: 10), web.debugDescription)
        XCTAssertTrue(web.staticTexts["Changes: 1"].exists)
        // The same link again: the page hears it again, and is not reloaded.
        web.links["Next episode"].tap()
        XCTAssertTrue(web.staticTexts["Changes: 2"].waitForExistence(timeout: 10), web.debugDescription)
        XCTAssertTrue(web.staticTexts["Loads: 1"].exists, "not reloaded")
        snap("page-link-episode")
        app.buttons["page.close"].tap()
        // The second link in the words: that episode.
        let links = app.links.matching(NSPredicate(format: "label CONTAINS %@", "pg_cinema"))
        XCTAssertTrue(links.firstMatch.waitForExistence(timeout: 10), app.debugDescription)
        XCTAssertEqual(links.count, 2)
        links.element(boundBy: 1).tap()
        XCTAssertTrue(web.staticTexts["Episode: 第2集 / 线路一"].waitForExistence(timeout: 20), web.debugDescription)
    }

    @MainActor
    func testRemoteControllerHasWebRTCNativeConsentAndDisconnectsInBackground() {
        let app = launch(["-myco-start", "remote", "-myco-route", "page:pg_remote"])
        let web = app.webViews.firstMatch
        XCTAssertTrue(web.buttons["Probe WebRTC"].waitForExistence(timeout: 20))
        web.buttons["Probe WebRTC"].tap()
        XCTAssertTrue(web.staticTexts["RTC ready"].waitForExistence(timeout: 20), "receive-only H.264/WebRTC must work in the actual App page origin")
        web.buttons["Connect test computer"].tap()
        let alert = app.alerts.firstMatch
        XCTAssertTrue(alert.waitForExistence(timeout: 10), web.debugDescription)
        XCTAssertTrue(alert.label.contains("Allow this remote connection?") || alert.staticTexts["Allow this remote connection?"].exists)
        XCTAssertTrue(alert.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Fixture Mac")).firstMatch.exists)
        alert.buttons["Don't allow"].tap()
        XCTAssertTrue(web.staticTexts["Denied"].waitForExistence(timeout: 10))
        web.buttons["Connect test computer"].tap()
        XCTAssertTrue(alert.waitForExistence(timeout: 10))
        alert.buttons["Connect"].tap()
        XCTAssertTrue(web.staticTexts["Connected test session"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["page.close"].waitForNonExistence(timeout: 5), "the native page toolbar must not cover the remote desktop")
        let landscape = expectation(for: NSPredicate { _, _ in web.frame.width > web.frame.height }, evaluatedWith: nil)
        wait(for: [landscape], timeout: 10)
        XCTAssertTrue(app.buttons["remote.exit"].exists, "trusted App exit remains available over page content")
        snap("remote-native-landscape")
        XCUIDevice.shared.press(.home)
        app.activate()
        XCTAssertTrue(web.staticTexts["Disconnected"].waitForExistence(timeout: 10))
        XCTAssertTrue(app.buttons["page.close"].waitForExistence(timeout: 10), "disconnect restores the normal App chrome")
        web.buttons["Connect test computer"].tap()
        XCTAssertTrue(alert.waitForExistence(timeout: 10))
        alert.buttons["Connect"].tap()
        XCTAssertTrue(web.staticTexts["Connected test session"].waitForExistence(timeout: 10))
        web.buttons["Attempt host action"].tap()
        XCTAssertTrue(web.staticTexts["Host refused"].waitForExistence(timeout: 10))
        web.buttons["Disconnect test session"].tap()
        XCTAssertTrue(app.buttons["page.close"].waitForExistence(timeout: 10))
        web.buttons["Connect test computer"].tap()
        XCTAssertTrue(alert.waitForExistence(timeout: 10))
        alert.buttons["Connect"].tap()
        XCTAssertTrue(app.buttons["remote.exit"].waitForExistence(timeout: 10))
        let draft = web.textViews["Local draft"]
        XCTAssertTrue(draft.waitForExistence(timeout: 5))
        let fullDesktop = web.frame
        draft.tap()
        draft.typeText("Unsent draft")
        let exit = app.buttons["remote.exit"]
        let moved = expectation(for: NSPredicate { _, _ in exit.frame.midX < web.frame.midX }, evaluatedWith: nil)
        wait(for: [moved], timeout: 5)
        XCTAssertEqual(web.frame.height, fullDesktop.height, accuracy: 1, "the software keyboard overlays the full-height remote WebView")
        XCTAssertEqual(web.frame.minY, fullDesktop.minY, accuracy: 1, "typing must not push the remote WebView upwards")
        snap("remote-keyboard-exit-away-from-send")
        exit.tap()
        XCTAssertTrue(alert.buttons["Stay connected"].waitForExistence(timeout: 5))
        alert.buttons["Stay connected"].tap()
        XCTAssertTrue(alert.waitForNonExistence(timeout: 5), "the cancelled confirmation must finish dismissing before another exit tap")
        XCTAssertTrue(web.exists, "an accidental tap must not end the connection")
        XCTAssertTrue(web.staticTexts["Connected test session"].exists)
        XCTAssertEqual(draft.value as? String, "Unsent draft", "cancel preserves the local draft")
        app.buttons["remote.exit"].tap()
        XCTAssertTrue(alert.buttons["Disconnect and exit"].waitForExistence(timeout: 5))
        alert.buttons["Disconnect and exit"].tap()
        XCTAssertTrue(web.waitForNonExistence(timeout: 10), "confirmed exit closes a connected remote page")
    }


    /// The Home and Lock Screen widgets (`-myco-widgets`), read from the
    /// demo workspace as the extension reads a real one: what waits for me
    /// with the newest question, who is at work, quota; only numbers with
    /// previews off; an older hub says it needs upgrading.
    @MainActor
    func testWidgetsShowWhatWaitsWhoWorksAndQuota() {
        var app = launch(["-myco-widgets", "YES", "-myco-widgets-case", "preview"], language: "zh")
        XCTAssertTrue(app.otherElements["widgets.preview"].waitForExistence(timeout: 20), "the widgets are read from the demo")
        XCTAssertTrue(app.staticTexts["导航栏放底部还是顶部？"].firstMatch.exists, "the newest question, with previews on")
        XCTAssertTrue(app.staticTexts["在改推送接口的测试"].firstMatch.exists, "what a busy agent says it does")
        XCTAssertTrue(app.staticTexts["14%"].firstMatch.exists, "the tightest quota left")
        snap("widgets-preview")

        app = launch(["-myco-widgets", "YES", "-myco-widgets-case", "private"], language: "zh")
        XCTAssertTrue(app.otherElements["widgets.private"].waitForExistence(timeout: 20))
        XCTAssertFalse(app.staticTexts["导航栏放底部还是顶部？"].firstMatch.exists, "no question's words with previews off")
        XCTAssertFalse(app.staticTexts["在改推送接口的测试"].firstMatch.exists, "nor what an agent works on")
        XCTAssertTrue(app.staticTexts["在问你"].firstMatch.exists, "only that something asks")
        snap("widgets-private")

        app = launch(["-myco-widgets", "YES", "-myco-widgets-case", "oldhub"], language: "zh")
        XCTAssertTrue(app.otherElements["widgets.oldhub"].waitForExistence(timeout: 20))
        XCTAssertTrue(app.staticTexts["需要升级 hub"].firstMatch.exists, "an older hub needs upgrading, nothing pieced together")
        snap("widgets-oldhub")

        app = launch(["-myco-widgets", "YES", "-myco-widgets-case", "preview"], language: "en", appearance: "dark")
        XCTAssertTrue(app.otherElements["widgets.preview"].waitForExistence(timeout: 20))
        XCTAssertTrue(app.staticTexts["Waiting for you"].firstMatch.exists)
        snap("widgets-preview-en-dark")
    }
}
