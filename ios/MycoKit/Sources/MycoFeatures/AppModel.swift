import AVFoundation
import Speech
import SwiftUI
import Observation
import WidgetKit
import MycoAPI
import MycoCore
import MycoStore
import MycoUI

/// The app as a whole: the workspaces this device joined, which one is on
/// screen, and where in it.
@MainActor
@Observable
public final class AppModel {
    /// The workspace on screen.
    public private(set) var session: WorkspaceSession?
    /// Every workspace joined, in the order they were joined.
    public private(set) var workspaces: [WorkspaceRecord] = []
    /// False until the app has looked for workspaces joined earlier.
    public private(set) var started = false
    /// The workspaces joined have been read: by `start`, or when the system
    /// woke the app without its UI (a VoIP token, a background refresh).
    /// Push devices are kept in step from then on; `started` stays the UI's.
    public private(set) var workspacesLoaded = false
    private var loadingWithoutUI: Task<Void, Never>?
    public let router = Router()

    /// A session per workspace joined, kept while the app runs: switching
    /// back to one finds it as it was, and the ones off screen are looked
    /// at now and then, to say when something new came there.
    private var sessions: [String: WorkspaceSession] = [:]

    /// What the app needs from outside, put together at its entry point.
    public struct Doors: Sendable {
        /// Makes the demo workspace (no hub behind it).
        public var demo: @MainActor @Sendable () -> WorkspaceSession
        /// The workspaces this device joined; nil when none can be (a preview).
        public var book: (any WorkspaceBook)?
        /// Makes the session of a workspace joined.
        public var session: @MainActor @Sendable (WorkspaceRecord, any HubAPI) -> WorkspaceSession
        /// Forgets what was kept on this device for a workspace that was left.
        public var forget: @MainActor @Sendable (String) async -> Void
        /// Something to hear speech with: the system's recognition, or a
        /// script in tests.
        public var speech: @MainActor @Sendable () -> any SpeechListener
        /// What shows notifications: the system, or a list in tests.
        public var notifier: @MainActor @Sendable () -> any Notifier
        /// The app left the front: the place to ask the system for a
        /// moment in the background later.
        public var leftFront: @MainActor @Sendable () -> Void
        /// Where the voice's keys are kept: the keychain, or memory in
        /// the demo and in tests.
        public var secrets: any SecretStore
        /// A voice call's microphone, model and voice from outside (a
        /// script, where nobody speaks and there are no keys); nil makes
        /// them from what is set in Settings.
        public var voice: (@MainActor @Sendable () -> VoiceStandIn)?

        public init(
            demo: @escaping @MainActor @Sendable () -> WorkspaceSession,
            book: (any WorkspaceBook)? = nil,
            session: @escaping @MainActor @Sendable (WorkspaceRecord, any HubAPI) -> WorkspaceSession = { record, hub in
                WorkspaceSession(id: record.id, name: Workspaces.displayName(of: record), hub: hub)
            },
            forget: @escaping @MainActor @Sendable (String) async -> Void = { _ in },
            speech: @escaping @MainActor @Sendable () -> any SpeechListener = { AppleSpeechListener() },
            notifier: @escaping @MainActor @Sendable () -> any Notifier = { SystemNotifier() },
            leftFront: @escaping @MainActor @Sendable () -> Void = {},
            secrets: any SecretStore = MemoryStore(),
            voice: (@MainActor @Sendable () -> VoiceStandIn)? = nil
        ) {
            self.demo = demo
            self.book = book
            self.session = session
            self.forget = forget
            self.speech = speech
            self.notifier = notifier
            self.leftFront = leftFront
            self.secrets = secrets
            self.voice = voice
        }
    }

    /// What stands in for a call's microphone, model and voice.
    public struct VoiceStandIn {
        public var audio: any VoiceAudio
        public var model: any VoiceModel
        public var speech: any VoiceSpeech

        public init(audio: any VoiceAudio, model: any VoiceModel, speech: any VoiceSpeech) {
            self.audio = audio
            self.model = model
            self.speech = speech
        }
    }

    /// Why joining did not work, in words for the person.
    public struct JoinFailure: Error, Sendable {
        public var message: String
        /// What to do about it, and the raw reason, when there are any.
        public var advice: String?
        public var detail: String?

        public init(message: String, advice: String? = nil, detail: String? = nil) {
            self.message = message
            self.advice = advice
            self.detail = detail
        }
    }

    private let doors: Doors
    /// The id the demo workspace goes by: it is never "left" on a hub.
    public static let demoID = "demo"

    /// A listener for one input's microphone.
    public func speechListener() -> any SpeechListener {
        doors.speech()
    }

    /// - Parameter session: a workspace to show at once (the demo, in tests);
    ///   nil looks for the ones joined earlier.
    public init(session: WorkspaceSession? = nil, doors: Doors) {
        WorkspaceSession.agentsLoaded = { MushroomLook.rememberWorkspaceFaces(of: $0) }
        FilePreview.words = { (L("关闭", "Close"), L("分享或存储", "Share or save")) }
        NoticeLine.moreWord = { L("更多", "More") }
        NoticeLine.closeWord = { L("关闭", "Close") }
        FilePreview.markdownWords = { (L("排版", "Formatted"), L("原文", "Source")) }
        UIBlockWords.words = {
            var words = UIBlockWords.Words()
            words.cannotDraw = L("这一块画不出来，原文：", "This block could not be drawn; its source:")
            words.diagram = L("图（Mermaid）", "Diagram (Mermaid)")
            words.passed = L("通过", "passed")
            words.failed = L("失败", "failed")
            words.skipped = L("跳过", "skipped")
            words.copied = L("已复制", "Copied")
            words.diff = L("改动", "Changes")
            return words
        }
        self.session = session
        self.doors = doors
        started = session != nil
        workspacesLoaded = session != nil
        let notifier = doors.notifier()
        self.notifier = notifier
        let settings = Self.savedNotifications()
        notifications = settings
        desk = NotificationDesk(notifier: notifier, settings: settings)
        (notifier as? SystemNotifier)?.onOpen = { [weak self] workspace, page in
            Task { await self?.open(workspace: workspace, page: page) }
        }
        (notifier as? SystemNotifier)?.onRemote = { [weak self] route in
            await self?.receiveRemoteNotice(route) ?? false
        }
        (notifier as? SystemNotifier)?.onReply = { [weak self] reply in
            _ = await self?.answer(reply)
        }
        if notifier is SystemNotifier {
            PushRegistration.shared.changed = { [weak self] in
                self?.pushRevision += 1
                Task { await self?.syncPushDevices() }
            }
        }
        if let session { watch(session) }
        Task { await readVoiceKeys() }
    }

    // MARK: Voice calls

    /// What the person chose for voice calls (the keys are in the keychain).
    public private(set) var voice: VoiceSettings = AppModel.savedVoice()
    /// Whether the model's key and the chosen speech service's are on
    /// this device.
    public private(set) var voiceHasModelKey = false
    public private(set) var voiceHasSpeechKey = false
    /// Doubao recognition's own key is here; and the Doubao speech key
    /// (which recognition uses when it has none of its own).
    public private(set) var voiceHasRecognitionKey = false
    public private(set) var voiceHasDoubaoSpeechKey = false
    /// How each workspace stood with the settings kept on it, at the last
    /// look: its name, and whether it has them.
    public private(set) var voiceSync: [VoiceSyncLine] = []
    /// The voice being tried in Settings, while it plays.
    @ObservationIgnored private var trial: AVAudioPlayer?

    /// A save and a look at the workspaces, one at a time.
    @ObservationIgnored private let voiceTurns = VoiceSharing.Turns()

    public struct VoiceSyncLine: Identifiable, Hashable, Sendable {
        public var id: String
        public var name: String
        public var state: VoiceSharing.State
    }

    // MARK: The network proxy

    /// How the app reaches its workspaces and the voice services: as the
    /// system has it, directly, or through a proxy set here.
    public private(set) var proxy: ProxySettings = AppModel.savedProxy()
    /// A password for the proxy is in the keychain.
    public private(set) var proxyHasPassword = false

    private static let proxyKey = "myco-network-proxy"

    private static func savedProxy() -> ProxySettings {
        guard let data = UserDefaults.standard.data(forKey: proxyKey),
              let settings = try? JSONDecoder().decode(ProxySettings.self, from: data)
        else { return ProxySettings() }
        return settings
    }

    /// Puts the saved setting in force: at launch, before anything is
    /// asked of a workspace, and when it is saved.
    private func applyProxy() async {
        let password = await secret(ProxySettings.passwordKey)
        proxyHasPassword = !password.isEmpty
        AppNetwork.shared.apply(proxy, password: password)
    }

    /// Keeps a proxy setting and puts it in force at once. A password
    /// left empty stays as it was; `forgetPassword`, or no user name,
    /// takes the saved one away.
    public func saveProxy(_ settings: ProxySettings, password: String = "", forgetPassword: Bool = false) async {
        var settings = settings
        settings.host = settings.host.trimmingCharacters(in: .whitespaces)
        settings.user = settings.user.trimmingCharacters(in: .whitespaces)
        guard settings.problem == nil else { return }
        proxy = settings
        UserDefaults.standard.set(try? JSONEncoder().encode(settings), forKey: Self.proxyKey)
        if forgetPassword || settings.user.isEmpty {
            try? await doors.secrets.setSecret(nil, for: ProxySettings.passwordKey)
        } else if !password.isEmpty {
            try? await doors.secrets.setSecret(password, for: ProxySettings.passwordKey)
        }
        await applyProxy()
    }

    /// One request through a setting, before it is saved: to a workspace
    /// that is not on the local network (those go direct, whatever is
    /// set), else to GitHub. With the password typed, else the one kept.
    public func tryProxy(_ settings: ProxySettings, password: String) async -> ProxyTrial {
        var password = password
        if password.isEmpty, !settings.user.isEmpty { password = await secret(ProxySettings.passwordKey) }
        var target = URL(string: "https://github.com/")!
        if let away = workspaces.first(where: { !ProxySettings.isLocal($0.url.host() ?? "") }) { target = away.url }
        // (`-myco-proxy-target <url>`: where a try goes, for tests.)
        if let given = UserDefaults.standard.string(forKey: "myco-proxy-target"), let url = URL(string: given) { target = url }
        return await ProxyTrial.run(settings, password: password, to: target)
    }

    private static let voiceKey = "myco-voice"

    private static func savedVoice() -> VoiceSettings {
        guard let data = UserDefaults.standard.data(forKey: voiceKey),
              let settings = try? JSONDecoder().decode(VoiceSettings.self, from: data)
        else { return VoiceSettings() }
        return settings
    }

    /// A call can start: the model is named and its key is here.
    public var voiceReady: Bool {
        doors.voice != nil || (voice.namesModel && voiceHasModelKey)
    }

    private func secret(_ name: String) async -> String {
        (try? await doors.secrets.secret(for: name)) ?? ""
    }

    private func readVoiceKeys() async {
        voiceHasModelKey = !(await secret(VoiceSettings.modelKey)).isEmpty
        voiceHasSpeechKey = !(await secret(VoiceSettings.speechKey(of: voice.provider))).isEmpty
        voiceHasRecognitionKey = !(await secret(VoiceSettings.recognitionKey)).isEmpty
        voiceHasDoubaoSpeechKey = !(await secret(VoiceSettings.speechKey(of: SpeechService.doubao.id))).isEmpty
    }

    /// What this device has for voice: the choices and every key.
    private func localVoice() async -> VoiceSharing.Local {
        var keys: [String: String] = [:]
        for service in SpeechService.all {
            keys[service.id] = await secret(VoiceSettings.speechKey(of: service.id))
        }
        return VoiceSharing.Local(
            settings: voice, modelKey: await secret(VoiceSettings.modelKey), speechKeys: keys, recognitionKey: await secret(VoiceSettings.recognitionKey))
    }

    /// Makes what is given this device's: the choices are kept, the keys
    /// go to the keychain (one that is gone is removed).
    private func keepVoice(_ local: VoiceSharing.Local) async {
        voice = local.settings
        UserDefaults.standard.set(try? JSONEncoder().encode(local.settings), forKey: Self.voiceKey)
        try? await doors.secrets.setSecret(local.modelKey.isEmpty ? nil : local.modelKey, for: VoiceSettings.modelKey)
        for service in SpeechService.all {
            let key = local.speechKeys[service.id] ?? ""
            try? await doors.secrets.setSecret(key.isEmpty ? nil : key, for: VoiceSettings.speechKey(of: service.id))
        }
        try? await doors.secrets.setSecret(local.recognitionKey.isEmpty ? nil : local.recognitionKey, for: VoiceSettings.recognitionKey)
        await readVoiceKeys()
    }

    /// Keeps what was set for voice, as changed now. A key left empty
    /// stays as it was; `forget` takes saved keys away. Then the person's
    /// other devices get it from the workspaces.
    public func saveVoice(
        _ settings: VoiceSettings, modelKey: String = "", speechKey: String = "", recognitionKey: String = "",
        forgetModelKey: Bool = false, forgetSpeechKey: Bool = false, forgetRecognitionKey: Bool = false
    ) async {
        // In turn with a look at the workspaces: one that began before
        // this save cannot put back what it replaces.
        await voiceTurns.take { [self] in
            await saveVoiceNow(
                settings, modelKey: modelKey, speechKey: speechKey, recognitionKey: recognitionKey,
                forgetModelKey: forgetModelKey, forgetSpeechKey: forgetSpeechKey, forgetRecognitionKey: forgetRecognitionKey)
        }
    }

    private func saveVoiceNow(
        _ settings: VoiceSettings, modelKey: String, speechKey: String, recognitionKey: String,
        forgetModelKey: Bool, forgetSpeechKey: Bool, forgetRecognitionKey: Bool
    ) async {
        var local = await localVoice()
        var settings = settings
        settings.baseURL = settings.baseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        settings.model = settings.model.trimmingCharacters(in: .whitespacesAndNewlines)
        settings.speaker = settings.speaker.trimmingCharacters(in: .whitespacesAndNewlines)
        settings.rate = min(100, max(-50, settings.rate))
        if SpeechService.named(settings.provider) == nil { settings.provider = "" }
        let modelKey = modelKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let speechKey = speechKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let service = settings.service.id
        if forgetModelKey { local.modelKey = "" } else if !modelKey.isEmpty { local.modelKey = modelKey }
        if forgetSpeechKey { local.speechKeys[service] = nil } else if !speechKey.isEmpty { local.speechKeys[service] = speechKey }
        let recognitionKey = recognitionKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if forgetRecognitionKey { local.recognitionKey = "" } else if !recognitionKey.isEmpty { local.recognitionKey = recognitionKey }
        // Only a real change is a change: looking at the page is not.
        var before = local.settings
        before.updatedAt = settings.updatedAt
        let changed = before != settings || !modelKey.isEmpty || !speechKey.isEmpty || !recognitionKey.isEmpty
            || forgetModelKey || forgetSpeechKey || forgetRecognitionKey
        if changed { settings.updatedAt = VoiceSharing.stamp(after: local.settings.updatedAt) }
        local.settings = settings
        await keepVoice(local)
        await syncVoiceNow()
    }

    /// Says one line in the voice chosen, to hear it before it is kept:
    /// with the key typed, else the one this device has. (The desktop
    /// app's "Try it".)
    public func tryVoice(_ settings: VoiceSettings, speechKey typed: String) async throws {
        let service = settings.service
        var key = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        if key.isEmpty { key = await secret(VoiceSettings.speechKey(of: service.id)) }
        let stand = doors.voice?()
        guard stand != nil || !key.isEmpty else { throw VoiceFailure(L("先填 API Key", "Type the API key first")) }
        let speech = stand?.speech ?? service.speech(key: key, settings: settings)
        let heard = Heard()
        try await speech.speak(VoiceSample.line(for: settings.speakerInUse, in: service, language: AppLanguage.current)) { samples, rate in
            heard.samples.append(samples)
            heard.rate = rate
        }
        // (A script has no sound to play.)
        guard stand == nil else { return }
        guard !heard.samples.isEmpty, heard.rate > 0 else {
            throw VoiceFailure(L("语音合成服务没有返回声音", "The speech service sent no audio"))
        }
        trial?.stop()
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .default)
        try? AVAudioSession.sharedInstance().setActive(true)
        let player = try AVAudioPlayer(data: VoiceSample.wav(heard.samples, rate: heard.rate))
        trial = player
        player.play()
    }

    /// What a voice being tried has said so far.
    @MainActor private final class Heard {
        var samples = Data()
        var rate = 0
    }

    /// Brings this device and its workspaces to the newest voice settings
    /// (`VoiceSharing`): what was set on another device since is taken,
    /// and what was set here goes to the workspaces that are behind.
    public func syncVoice() async {
        await voiceTurns.take { [self] in await syncVoiceNow() }
    }

    private func syncVoiceNow() async {
        guard doors.voice == nil else { return }
        var all = Array(sessions.values)
        if let current = session, sessions[current.id] == nil, current.id != Self.demoID { all.append(current) }
        let names = Dictionary(all.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
        let local = await localVoice()
        let (next, states) = await VoiceSharing.sync(local, with: all.map { (id: $0.id, hub: $0.hub) })
        if next != local { await keepVoice(next) }
        voiceSync = states.map { VoiceSyncLine(id: $0.key, name: names[$0.key] ?? $0.key, state: $0.value) }
            .sorted { $0.name < $1.name }
    }

    /// A voice call with the agent of a conversation: the phone's
    /// microphone, the model set in Settings, and the speech service
    /// chosen there (the phone's own voice when there is no key for it).
    /// Nil when voice is not set up yet.
    public func call(
        in conversation: ConversationModel, of session: WorkspaceSession, incoming: IncomingCall? = nil, systemManaged: Bool = false,
        timeline: CallTimeline? = nil
    ) async -> VoiceCall? {
        let hub: any VoiceHub
        if let incoming {
            let consultation = IncomingCallVoice(session: session, conversation: conversation, request: incoming)
            consultation.invalidated = { [weak self] in self?.hangUp() }
            // Read while the keys, the audio and the microphone get ready:
            // the opening turn waits for it, nothing before that does.
            consultation.prefetch()
            hub = consultation
        } else {
            hub = ConversationVoice(session: session, model: conversation)
        }
        if let stand = doors.voice?() {
            return VoiceCall(.init(audio: stand.audio, model: stand.model, speech: stand.speech, hub: hub, timeline: timeline))
        }
        var key = await secret(VoiceSettings.modelKey)
        if !voice.namesModel || key.isEmpty {
            // Maybe set up on another device since.
            await syncVoice()
            key = await secret(VoiceSettings.modelKey)
        }
        guard voice.namesModel, !key.isEmpty else { return nil }
        let speechKey = await secret(VoiceSettings.speechKey(of: voice.provider))
        let speech: any VoiceSpeech = speechKey.isEmpty
            ? SystemSpeech(language: .current) : voice.service.speech(key: speechKey, settings: voice)
        let chat = OpenAIChat(
            base: voice.baseURL, model: voice.model, key: key,
            session: "myco-voice-" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased())
        // The end of the last call with this agent goes into this one's
        // instructions, and this one's end is kept for the next: on this
        // device only.
        let memos = FileMemoStore.standard
        let memoKey = VoiceMemo.key(workspace: session.id, agent: conversation.agent)
        let language = AppLanguage.current
        // Doubao hears the person when there is a key for it (its own, or
        // the Doubao speech key), unless the iPhone's own was chosen.
        let hearing = voice.recognitionKey(
            own: await secret(VoiceSettings.recognitionKey), doubaoSpeech: await secret(VoiceSettings.speechKey(of: SpeechService.doubao.id)))
        return VoiceCall(.init(
            audio: AppleVoiceAudio(recognitionKey: hearing, systemManaged: systemManaged), model: chat, speech: speech, hub: hub, language: language,
            memo: incoming == nil ? (VoiceMemos.memo(for: memoKey, in: memos)?.prompt(language: language) ?? "") : "",
            ended: { history in
                if incoming == nil { VoiceMemos.keep(history, for: memoKey, in: memos) }
            },
            timeline: timeline))
    }

    // MARK: The one voice call

    /// A voice call that is on: with whom, and in which workspace.
    public struct OngoingCall: Identifiable {
        public let id = UUID()
        public let call: VoiceCall
        public let workspace: String
        public let agent: String
        /// The agent's name as the app showed it when the call began.
        public let name: String
        public var request: IncomingCall? = nil
    }

    /// The call lives here, not in the page it was started from: going to
    /// another chat, a project or the settings does not hang up. There is
    /// one at a time (one microphone, one voice), so calling another agent
    /// hangs up the call before. The desktop app's rule.
    public private(set) var ongoing: OngoingCall?

    /// Why the last call ended by itself (no microphone, no permission),
    /// and with whom: said in that agent's chat.
    public private(set) var callProblem: (workspace: String, agent: String, problem: DictationProblem)?

    /// How long the microphone is given to be let go by the call before,
    /// when one call takes another's place.
    static let betweenCalls: Duration = .milliseconds(600)

    /// The call with this agent, if it is the one that is on.
    /// The call shows full screen over its chat (as it starts), or as the
    /// bar above the input.
    public var callFull = true

    public func call(with agent: String, in workspace: String) -> VoiceCall? {
        guard let ongoing, ongoing.agent == agent, ongoing.workspace == workspace, ongoing.call.state != .ended else { return nil }
        return ongoing.call
    }

    /// Starts a voice call with a conversation's agent, after hanging up
    /// the one before. False when voice is not set up after all.
    public func startCall(in conversation: ConversationModel, of session: WorkspaceSession) async -> Bool {
        guard let new = await call(in: conversation, of: session) else { return false }
        let before = ongoing
        before?.call.hangUp()
        callProblem = nil
        ongoing = OngoingCall(call: new, workspace: session.id, agent: conversation.agent, name: session.displayName(of: conversation.agent))
        callFull = true
        // In turn: the microphone is the earlier call's for a moment yet.
        if before != nil { try? await Task.sleep(for: Self.betweenCalls) }
        // (hung up meanwhile, or yet another call took its place)
        guard ongoing?.call === new else { return true }
        new.start()
        return true
    }

    public func hangUp() {
        incomingAttempt += 1
        ongoing?.call.hangUp()
        systemIncoming?.end()
    }

    /// The call is over (hung up, or it ended by itself): it is put away,
    /// and why it ended is kept for its chat to say.
    public func callEnded() {
        guard let ended = ongoing, ended.call.state == .ended else { return }
        if let request = ended.request, let hub = knownSession(ended.workspace)?.hub {
            Task { await ended.call.finishConsultationRecords(); _ = try? await hub.incomingCallAction(request.id, action: ended.call.problem == nil ? "end" : "fail") }
        }
        if let problem = ended.call.problem { callProblem = (ended.workspace, ended.agent, problem) }
        ongoing = nil
        if let request = ended.request, systemIncoming?.current?.callID == request.id { systemCallID = nil; systemOffer = nil; systemIncoming?.end(failed: ended.call.problem != nil) }
    }

    /// What was said about the last call has been dealt with.
    public func forgetCallProblem() {
        callProblem = nil
    }

    // MARK: Incoming calls

    @ObservationIgnored private var systemIncoming: SystemIncomingCalls?
    private var systemCallID: UUID?
    private var systemOffer: OfferedCall?
    public var hasSystemCall: Bool { systemIncoming?.current != nil }

    /// Bound at process launch, independent of SwiftUI scene activation.
    public func attachSystemIncoming(_ controller: SystemIncomingCalls = .shared) {
        systemIncoming = controller
        controller.configure(.init(
            verify: { [weak self] offer in await self?.verifySystemIncoming(offer) ?? false },
            prepare: { [weak self] offer in
                guard let self, await self.verifySystemIncoming(offer), let offered = self.systemOffer else { return false }
                do { try AVAudioSession.sharedInstance().setCategory(.playAndRecord, mode: .voiceChat, options: [.defaultToSpeaker, .allowBluetooth]) }
                catch { return false }
                return await self.acceptIncoming(offered, systemCall: offer.uuid)
            },
            activate: { [weak self] offer in
                guard let self, self.systemCallID == offer.uuid, self.ongoing?.request?.id == offer.callID else { return }
                self.ongoing?.call.start()
                if self.active { Task { await self.open(workspace: offer.workspace, page: "agent:" + offer.agent) } }
            },
            stop: { [weak self] offer in self?.stopSystemIncoming(offer) },
            mute: { [weak self] muted in self?.ongoing?.call.setMuted(muted) }))
        controller.tokenChanged = { [weak self] in
            Task { guard let self else { return }; await self.loadWithoutUI(); self.pushRevision += 1; await self.syncPushDevices() }
        }
        // Always: whether calls ring is this phone's call_mode at the Hub.
        controller.register(enabled: true)
    }

    private func systemWorkspace(_ id: String) async -> WorkspaceSession? {
        if let known = knownSession(id) { return known }
        guard let book = doors.book, let record = await book.all().first(where: { $0.id == id }),
              let hub = await book.hub(of: id) else { return nil }
        if let known = knownSession(id) { return known }
        let one = doors.session(record, hub)
        sessions[id] = one
        if !workspaces.contains(where: { $0.id == id }) { workspaces.append(record) }
        watch(one)
        return one
    }

    private func verifySystemIncoming(_ offer: SystemCallOffer) async -> Bool {
        guard systemIncoming?.current?.uuid == offer.uuid, incomingAlertsAllowed(in: offer.workspace),
              !declinedCalls.contains(offer.workspace + "|" + offer.callID),
              let one = await systemWorkspace(offer.workspace), !isMuted(offer.agent, in: one.id) else { return false }
        if let ongoing {
            guard ongoing.request?.id == offer.callID, ongoing.workspace == offer.workspace, ongoing.call.state != .ended else { return false }
        }
        do {
            try await one.hub.incomingCallPresence(true)
            let calls = try await one.hub.incomingCalls()
            guard systemIncoming?.current?.uuid == offer.uuid,
                  let request = calls.first(where: { $0.id == offer.callID }), request.agent == offer.agent,
                  request.channel == "app_call", !request.needsApproval,
                  request.state == "connected" || request.pending && request.expiresAt > Date() else { return false }
            if request.state == "connected" { _ = try await one.hub.connectedIncomingCall(request.id) }
            systemOffer = OfferedCall(workspace: one.id, request: request)
            return true
        } catch { return false }
    }

    private func stopSystemIncoming(_ offer: SystemCallOffer) {
        incomingAttempt += 1
        systemCallID = nil
        if ongoing?.request?.id == offer.callID { ongoing?.call.hangUp(); callEnded() }
        else if let offered = systemOffer, let one = knownSession(offer.workspace) {
            let action = offered.request.state == "connected" ? "end" : "reject"
            Task { _ = try? await one.hub.incomingCallAction(offer.callID, action: action) }
        }
        declinedCalls.insert(offer.workspace + "|" + offer.callID)
        UserDefaults.standard.set(Array(declinedCalls), forKey: "myco-declined-calls")
        systemOffer = nil
        incoming = nil
    }

    private func incomingPermissions() async -> Bool {
        if doors.voice != nil { return true }
        await readVoiceKeys()
        if !voiceReady { await syncVoice(); await readVoiceKeys() }
        guard voiceReady else { return false }
        guard await AVAudioApplication.requestRecordPermission() else { return false }
        let recognition = voice.recognitionKey(own: await secret(VoiceSettings.recognitionKey), doubaoSpeech: await secret(VoiceSettings.speechKey(of: SpeechService.doubao.id)))
        if recognition != nil { return true }
        return await withCheckedContinuation { continuation in
            SFSpeechRecognizer.requestAuthorization { status in continuation.resume(returning: status == .authorized) }
        }
    }


    public struct OfferedCall: Identifiable {
        public var id: String { workspace + "|" + request.id }
        public var workspace: String
        public var request: IncomingCall
    }
    public var incoming: OfferedCall?
    public private(set) var incomingProblem: String?
    public private(set) var incomingEnabled = false
    /// The workspace's call policy as last read: its daily limit, quiet
    /// hours and how many calls have rung today (absent on older Hubs).
    public var incomingPolicy: IncomingCallPolicy? {
        guard var policy = savedIncomingPolicy else { return nil }
        for edit in pendingPolicyEdits { edit(&policy) }
        return policy
    }
    /// The policy as the Hub last said it is.
    private var savedIncomingPolicy: IncomingCallPolicy?
    /// Changes chosen but not saved yet: shown at once, and dropped again
    /// when saving them fails. Quick changes build on each other.
    private var pendingPolicyEdits: [(inout IncomingCallPolicy) -> Void] = []
    /// The workspace's calls of the last week, newest first, including those
    /// its call rules held back without ringing.
    public private(set) var recentCalls: [IncomingCall] = []
    /// Whether the Hub has this phone down for full-screen (VoIP) calls, by
    /// workspace. Calls are not shown as ready until it has.
    public private(set) var incomingReady: [String: Bool] = [:]
    private var acceptingCall = false
    private var incomingAttempt = 0
    private var incomingPolicyRequest = 0
    private var declinedCalls = Set(UserDefaults.standard.stringArray(forKey: "myco-declined-calls") ?? [])

    private func knownSession(_ id: String) -> WorkspaceSession? {
        sessions[id] ?? (session?.id == id ? session : nil)
    }

    public func loadIncomingPolicy() async {
        guard let session else { return }
        incomingPolicyRequest += 1
        let revision = incomingPolicyRequest
        do {
            let policy = try await session.hub.incomingCallPolicy()
            guard self.session === session, incomingPolicyRequest == revision else { return }
            incomingEnabled = policy.enabled && incomingAlertsAllowed(in: session.id)
            savedIncomingPolicy = policy
            pendingPolicyEdits = []
            incomingProblem = nil
        } catch {
            guard self.session === session, incomingPolicyRequest == revision else { return }
            pendingPolicyEdits = []
            incomingEnabled = false
            incomingProblem = L("工作区暂不支持来电，或连接失败。", "Incoming calls are unavailable or the workspace cannot be reached.")
        }
    }

    /// Reads the workspace's recent calls for the list in Settings. Kept
    /// apart from the policy: an older Hub without the list still has one.
    public func loadRecentCalls() async {
        guard let session else { return }
        let calls = (try? await session.hub.incomingCalls()) ?? []
        guard self.session === session else { return }
        recentCalls = CallRecords.recent(calls)
    }

    /// Sets how many calls may ring a day (1–100) on the workspace's policy.
    public func setIncomingDailyLimit(_ limit: Int) async {
        guard (1...100).contains(limit) else { return }
        await editIncomingPolicy(failure: L("没能保存每日来电上限，请重试。", "Could not save the daily call limit. Try again.")) {
            $0.dailyLimit = limit
        }
    }

    /// Sets the call quiet hours, in the workspace policy's own time zone;
    /// equal bounds mean none. The Hub keeps them: the phone has no copy.
    public func setIncomingQuietHours(from: Int, to: Int) async {
        guard (0..<1440).contains(from), (0..<1440).contains(to) else { return }
        await editIncomingPolicy(failure: L("没能保存来电免打扰时段，请重试。", "Could not save the call quiet hours. Try again.")) {
            $0.quietFrom = from
            $0.quietTo = to
        }
    }

    /// Sets the time zone the call quiet hours (and the daily count) follow.
    public func setIncomingQuietZone(_ zone: String) async {
        guard TimeZone(identifier: zone) != nil else { return }
        await editIncomingPolicy(failure: L("没能保存来电时区，请重试。", "Could not save the call time zone. Try again.")) {
            $0.zone = zone
        }
    }

    /// Changes the workspace's call policy: shown at once, then saved on the
    /// Hub's newest version, so a change made elsewhere meanwhile is kept.
    private func editIncomingPolicy(failure: String, _ edit: @escaping (inout IncomingCallPolicy) -> Void) async {
        guard let session else { return }
        incomingPolicyRequest += 1
        let revision = incomingPolicyRequest
        pendingPolicyEdits.append(edit)
        let edits = pendingPolicyEdits
        do {
            var policy = try await session.hub.incomingCallPolicy()
            guard self.session === session, incomingPolicyRequest == revision else { return }
            savedIncomingPolicy = policy
            for edit in edits { edit(&policy) }
            policy.usedToday = nil
            policy = try await session.hub.saveIncomingCallPolicy(policy)
            guard self.session === session, incomingPolicyRequest == revision else { return }
            savedIncomingPolicy = policy
            pendingPolicyEdits = []
            incomingProblem = nil
        } catch {
            guard self.session === session, incomingPolicyRequest == revision else { return }
            // Not saved: what the Hub has is shown again.
            pendingPolicyEdits = []
            incomingProblem = failure
        }
    }

    private func incomingAlertsAllowed(in workspace: String) -> Bool {
        UserDefaults.standard.bool(forKey: "myco-incoming-alerts." + workspace)
    }

    public func setIncomingEnabled(_ enabled: Bool) async {
        guard let session else { return }
        incomingPolicyRequest += 1
        let revision = incomingPolicyRequest
        if !enabled {
            incomingAttempt += 1
            UserDefaults.standard.set(false, forKey: "myco-incoming-alerts." + session.id)
            incomingEnabled = false
            if systemIncoming?.current?.workspace == session.id { systemIncoming?.end() }
            if incoming?.workspace == session.id { incoming = nil }
            if ongoing?.workspace == session.id, ongoing?.request != nil { hangUp() }
            pushRevision += 1
            await syncPushDevices()
            return
        }
        guard await incomingPermissions() else {
            incomingProblem = L("请先配置语音，并允许麦克风和语音识别，才能在锁屏接听。", "Set up voice and allow the microphone and speech recognition before answering on the lock screen.")
            return
        }
        guard self.session === session, incomingPolicyRequest == revision else { return }
        do {
            var policy = try await session.hub.incomingCallPolicy()
            guard self.session === session, incomingPolicyRequest == revision else { return }
            if !policy.enabled {
                policy.enabled = true
                if policy.zone.isEmpty { policy.zone = TimeZone.current.identifier }
                policy = try await session.hub.saveIncomingCallPolicy(policy)
            }
            guard self.session === session, incomingPolicyRequest == revision else { return }
            UserDefaults.standard.set(policy.enabled, forKey: "myco-incoming-alerts." + session.id)
            incomingEnabled = policy.enabled
            savedIncomingPolicy = policy
            pendingPolicyEdits = []
            incomingProblem = nil
            pushRevision += 1
            await syncPushDevices()
        } catch {
            guard self.session === session, incomingPolicyRequest == revision else { return }
            incomingProblem = L("没能保存来电设置，请重试。", "Could not save incoming call settings. Try again.")
        }
    }

    /// Refresh each workspace; a remote notification is only a hint, never authority.
    private var incomingSessions: [WorkspaceSession] {
        var all = Array(sessions.values)
        if let current = session, sessions[current.id] == nil { all.append(current) }
        return all
    }

    /// A dedicated foreground heartbeat. Loading voice keys or fetching the
    /// message list must never withdraw an already-ringing phone's lease.
    public func renewIncomingCallPresence() async {
        guard active else { return }
        await withTaskGroup(of: Void.self) { group in
            for one in incomingSessions {
                let allowed = incomingAlertsAllowed(in: one.id) || doors.voice != nil
                group.addTask { try? await one.hub.incomingCallPresence(allowed) }
            }
        }
    }

    public func refreshIncomingCalls() async {
        guard active else { return }
        await withTaskGroup(of: Void.self) { group in
            for one in incomingSessions {
                group.addTask { [weak self, one] in await self?.refreshIncomingCalls(in: one) }
            }
        }
    }

    private func refreshIncomingCalls(in one: WorkspaceSession) async {
        do {
            let allowed = incomingAlertsAllowed(in: one.id) || doors.voice != nil
            try await one.hub.incomingCallPresence(allowed)
            let calls = try await one.hub.incomingCalls()
            guard active, knownSession(one.id) === one else { return }
            for request in calls where request.pending && declinedCalls.contains(one.id + "|" + request.id) {
                _ = try? await one.hub.incomingCallAction(request.id, action: "reject")
            }
            if let ongoing, ongoing.workspace == one.id, let request = ongoing.request {
                let checked = try await one.hub.connectedIncomingCall(request.id)
                if checked.taskId != request.taskId || checked.agent != request.agent { hangUp() }
            }
            if let offered = incoming, offered.workspace == one.id,
               !calls.contains(where: { $0.id == offered.request.id && $0.pending && $0.expiresAt > Date() }) { incoming = nil }
            if (incomingAlertsAllowed(in: one.id) || doors.voice != nil), !acceptingCall, incoming == nil, ongoing == nil, systemIncoming?.current == nil,
               let request = calls.first(where: { $0.channel == "app_call" && $0.pending && $0.expiresAt > Date() && !isMuted($0.agent, in: one.id) && !notifications.isQuiet(at: Date()) && !declinedCalls.contains(one.id + "|" + $0.id) }) {
                if let systemIncoming {
                    let fields = ["workspace_id": one.id, "call_id": request.id, "call_uuid": (request.callUuid.flatMap(UUID.init(uuidString:)) ?? SystemCallOffer.uuid(for: request.id)).uuidString, "agent": request.agent, "agent_display_name": one.displayName(of: request.agent), "reason": request.reason]
                    if let offer = SystemCallOffer(fields: fields) { systemIncoming.receive(offer) }
                } else { incoming = OfferedCall(workspace: one.id, request: request) }
            }
        } catch {
            if ongoing?.workspace == one.id, ongoing?.request != nil { hangUp() }
        }
    }

    public func declineIncoming(_ offered: OfferedCall) async {
        declinedCalls.insert(offered.id)
        if declinedCalls.count > 300 { declinedCalls = Set(declinedCalls.sorted().suffix(299)); declinedCalls.insert(offered.id) }
        UserDefaults.standard.set(Array(declinedCalls), forKey: "myco-declined-calls")
        incoming = nil
        guard let one = knownSession(offered.workspace) else { return }
        _ = try? await one.hub.incomingCallAction(offered.request.id, action: "reject")
    }

    @discardableResult
    public func acceptIncoming(_ offered: OfferedCall, systemCall: UUID? = nil) async -> Bool {
        func available() -> Bool { systemCall.map { systemIncoming?.current?.uuid == $0 } ?? active }
        guard available(), !acceptingCall, ongoing == nil, !declinedCalls.contains(offered.id),
              incomingAlertsAllowed(in: offered.workspace) || doors.voice != nil,
              let one = knownSession(offered.workspace) else { return false }
        if let systemCall { systemCallID = systemCall }
        acceptingCall = true
        incomingAttempt += 1
        let attempt = incomingAttempt
        incoming = nil
        defer { acceptingCall = false }
        // From the answer to the first sound, stage by stage, in the log.
        let timeline = CallTimeline()
        do {
            // The lease and the list are independent: one round trip, not two.
            let hub = one.hub
            async let presence: Void = hub.incomingCallPresence(true)
            let listed = try await hub.incomingCalls()
            try await presence
            timeline.mark("listed")
            guard var request = listed.first(where: { $0.id == offered.request.id }),
                  request.channel == "app_call", request.agent == offered.request.agent, request.taskId == offered.request.taskId,
                  request.pending, request.expiresAt > Date(), available(), attempt == incomingAttempt else { return false }
            guard !request.needsApproval else { return false }
            if request.state == "requested" { request = try await one.hub.incomingCallAction(request.id, action: "ring") }
            guard available(), attempt == incomingAttempt, request.state == "ringing" else { return false }
            request = try await one.hub.incomingCallAction(request.id, action: "accept")
            guard request.state == "connected" else { return false }
            timeline.mark("accepted")
            let conversation = one.conversation(with: request.agent)
            if systemCall == nil { await conversation.reload() }
            guard let voiceCall = await call(in: conversation, of: one, incoming: request, systemManaged: systemCall != nil, timeline: timeline),
                  available() else {
                _ = try? await one.hub.incomingCallAction(request.id, action: "fail")
                incomingProblem = L("先在设置里配置语音聊天。", "Set up voice chat in Settings first.")
                return false
            }
            timeline.mark("voice_ready")
            // Recheck after model/key/microphone preparation; no stale start after hangup or cancellation.
            _ = try await one.hub.connectedIncomingCall(request.id)
            timeline.mark("rechecked")
            guard available(), attempt == incomingAttempt, ongoing == nil, knownSession(one.id) === one,
                  incomingAlertsAllowed(in: one.id) || doors.voice != nil else {
                _ = try? await one.hub.incomingCallAction(request.id, action: "end")
                return false
            }
            ongoing = OngoingCall(call: voiceCall, workspace: one.id, agent: request.agent, name: one.displayName(of: request.agent), request: request)
            callFull = true
            if systemCall == nil { await open(workspace: one.id, page: "agent:" + request.agent) }
            guard available(), attempt == incomingAttempt, ongoing?.call === voiceCall, incomingAlertsAllowed(in: one.id) || doors.voice != nil else {
                voiceCall.hangUp()
                _ = try? await one.hub.incomingCallAction(request.id, action: "end")
                return false
            }
            if systemCall == nil { voiceCall.start() }
            return true
        } catch {
            _ = try? await one.hub.incomingCallAction(offered.request.id, action: "fail")
            incomingProblem = L("来电已结束、在别处接听，或暂时连不上。", "This call ended, was answered elsewhere, or cannot connect.")
        }
        return false
    }

    // MARK: Notifications

    private let notifier: any Notifier
    private let desk: NotificationDesk
    /// What the person chose about being told of new messages.
    public private(set) var notifications: NotificationSettings
    /// The person turned notifications on here, but the system does not
    /// allow them: Settings is where that is changed.
    public private(set) var notificationsRefused = false
    /// The app is in front.
    public var active = true {
        didSet {
            if !active, oldValue {
                doors.leftFront()
                // What is on screen now is what the widgets show next
                // (in the language chosen meanwhile).
                Task {
                    await shareWithWidgets()
                    reloadWidgets(force: true)
                }
            }
            if active != oldValue {
                pushRevision += 1
                Task { await syncPushDevices() }
            }
        }
    }
    /// A notification tapped before the workspaces were read.
    private var pendingOpen: (workspace: String, page: String)?

    private static let notificationsKey = "myco-notifications"

    private static func savedNotifications() -> NotificationSettings {
        guard let data = UserDefaults.standard.data(forKey: notificationsKey),
              let settings = try? JSONDecoder().decode(NotificationSettings.self, from: data)
        else { return NotificationSettings() }
        return settings
    }

    /// Changes what the person chose, and keeps it.
    public func setNotifications(_ change: (inout NotificationSettings) -> Void) {
        change(&notifications)
        desk.settings = notifications
        // A launch argument (`-myco-notifications fresh`, the UI tests')
        // stands in for what was saved: this run reads the argument, so a
        // save would only reach the next launch, which never chose it.
        if UserDefaults.standard.volatileDomain(forName: UserDefaults.argumentDomain)[Self.notificationsKey] == nil {
            UserDefaults.standard.set(try? JSONEncoder().encode(notifications), forKey: Self.notificationsKey)
        }
        pushRevision += 1
        Task { await syncPushDevices() }
        Task { await shareWithWidgets() }
    }

    /// Turns notifications on (the system asks the person the first time)
    /// or off.
    public func setNotificationsEnabled(_ on: Bool) async {
        guard on else {
            notificationsRefused = false
            setNotifications { $0.enabled = false }
            return
        }
        let allowed = await notifier.authorized(asking: true)
        notificationsRefused = !allowed
        setNotifications { $0.enabled = allowed }
    }

    public func isMuted(_ party: String, in workspace: String) -> Bool {
        notifications.muted.contains(NotificationSettings.muteKey(workspace: workspace, party: party))
    }

    public func setMuted(_ muted: Bool, _ party: String, in workspace: String) {
        let key = NotificationSettings.muteKey(workspace: workspace, party: party)
        setNotifications { if muted { $0.muted.insert(key) } else { $0.muted.remove(key) } }
    }

    /// Has a session tell when it refreshed, to announce what is new there.
    private func watch(_ session: WorkspaceSession) {
        session.refreshed = { [weak self] session in
            Task { await self?.announce(session) }
        }
    }

    /// The conversation on screen now: nothing in it needs announcing.
    private var onScreen: (workspace: String, party: String)? {
        guard let session, router.sheet == nil else { return nil }
        let path: [Route]
        switch router.tab {
        case .chats: path = router.chatsPath
        case .projects: path = router.projectsPath
        case .workbench: path = router.workbenchPath
        }
        switch path.last {
        case .agent(let name, _):
            return (session.id, name)
        case .project(let name):
            return session.project(name).flatMap { session.coordinator(of: $0) }.map { (session.id, $0) }
        default:
            return nil
        }
    }

    private func announce(_ session: WorkspaceSession) async {
        desk.onScreen = onScreen
        desk.severalWorkspaces = workspaces.count > 1
        // A configured APNs channel owns delivery for this workspace, avoiding
        // duplicate local banners when a background alert was already delivered.
        if !remoteConfigured.contains(session.id) { await desk.check(session, active: active) }
        var unread = sessions.values.reduce(0) { $0 + $1.unreadCount }
        if let current = self.session, sessions[current.id] == nil { unread += current.unreadCount }
        await notifier.setBadge(notifications.enabled ? unread : 0)
    }

    /// A notification was tapped: its workspace comes on screen, on the
    /// conversation it was about.
    public func open(workspace: String, page: String) async {
        guard started else {
            pendingOpen = (workspace, page)
            return
        }
        if session?.id != workspace { await switchTo(workspace) }
        guard session?.id == workspace else { return }
        _ = router.open(spec: page)
    }

    /// A widget was tapped: its workspace comes on screen, on the
    /// conversation it showed, at the task that waits when it named one.
    public func open(_ link: WidgetLink) async {
        var page = link.page
        if let focus = link.focus, page.hasPrefix("agent:"), !focus.contains("#") { page += "#" + focus }
        await open(workspace: link.workspace, page: page)
    }

    public private(set) var pushStatus: [String: String] = [:]
    private var remoteConfigured: Set<String> = []
    private var pushRevoked: Set<String> = []
    private var pushRevision = 0
    private var syncingPush = false
    private var pushSent: [String: (request: PushDeviceRequest, at: Date)] = [:]

    /// Serial reconciliation retries failed registrations on foreground refresh.
    /// Device tokens and credentials are never included in errors or UI.
    public func syncPushDevices() async {
        guard workspacesLoaded, notifier is SystemNotifier, !syncingPush else { return }
        syncingPush = true
        let revision = pushRevision
        defer {
            syncingPush = false
            if revision != pushRevision { Task { await syncPushDevices() } }
        }
        let allowed = await notifier.authorized(asking: false)
        if notifications.enabled && allowed, PushRegistration.shared.token == nil {
            PushRegistration.shared.register()
            for id in sessions.keys {
                pushStatus[id] = PushRegistration.shared.failed
                    ? L("远程通知注册失败，将重试。", "Remote notification registration failed; will retry.")
                    : L("正在注册远程通知…", "Registering remote notifications…")
            }
            if systemIncoming?.token == nil { return }
        }
        for one in Array(sessions.values) where one.id != Self.demoID {
            do {
                let callsEnabled = incomingAlertsAllowed(in: one.id)
                let voip = callsEnabled ? systemIncoming?.token ?? "" : ""
                let alertEnabled = notifications.enabled && allowed
                if !alertEnabled && voip.isEmpty {
                    if pushRevoked.contains(one.id) { continue }
                    do { try await one.hub.revokePushDevice() }
                    catch let error as HubError where error.error == "not_found" { /* Old Hub or already removed. */ }
                    pushRevoked.insert(one.id)
                    remoteConfigured.remove(one.id)
                    pushSent[one.id] = nil
                    pushStatus[one.id] = nil
                    incomingReady[one.id] = false
                    continue
                }
                let token = alertEnabled ? PushRegistration.shared.token ?? "" : ""
                guard !token.isEmpty || !voip.isEmpty else { continue }
                pushRevoked.remove(one.id)
                let prefix = one.id + "|"
                let mutedAgents = Set(notifications.muted.filter { $0.hasPrefix(prefix) }.map { String($0.dropFirst(prefix.count)) })
                var mutedTargets = Set(mutedAgents.map { "agent:" + $0 })
                for project in one.projects {
                    if let coordinator = one.coordinator(of: project), mutedAgents.contains(coordinator) {
                        mutedTargets.insert("project:" + project.name)
                    }
                }
                let request = PushDeviceRequest(
                    workspaceId: one.id, environment: PushRegistration.environment, alertToken: token, voipToken: voip, locale: AppLanguage.current.rawValue,
                    callMode: callsEnabled && !voip.isEmpty ? "voip" : "off",
                    notificationPrefs: PushNotificationPreferences(
                        enabled: alertEnabled, progressToo: notifications.progressToo, quietHours: notifications.quietHours,
                        quietFrom: notifications.quietFrom, quietTo: notifications.quietTo, zone: TimeZone.current.identifier,
                        mutedTargets: mutedTargets.sorted(), preview: notifications.showsPreview ? "full" : "none"))
                if let previous = pushSent[one.id], previous.request == request, Date().timeIntervalSince(previous.at) < 24 * 60 * 60 { continue }
                let result = try await one.hub.registerPushDevice(request)
                guard sessions[one.id] === one else { continue }
                pushSent[one.id] = (request, Date())
                incomingReady[one.id] = Self.callsReady(request, result)
                if result.callReregister == true { pushSent[one.id] = nil }
                if result.supported && result.configured { remoteConfigured.insert(one.id) }
                else { remoteConfigured.remove(one.id) }
                pushStatus[one.id] = result.configured
                    ? L("远程通知已就绪", "Remote notifications ready")
                    : L("工作区尚未配置远程通知；暂用本地检查。", "Remote notifications are not configured; using local checks.")
            } catch let error as HubError where error.error == "permission_denied" {
                remoteConfigured.remove(one.id)
                pushStatus[one.id] = L("请用本人的设备链接重新加入工作区，再开启通知。", "Rejoin with your personal device link, then enable notifications.")
            } catch let error as HubError where error.error == "not_found" || error.error == "unsupported" {
                remoteConfigured.remove(one.id)
                pushStatus[one.id] = L("工作区需要升级才能接收远程通知；暂用本地检查。", "Update the workspace for remote notifications; using local checks.")
            } catch {
                // Preserve configured delivery ownership on a transient network failure.
                pushStatus[one.id] = L("通知设置尚未同步，将重试。", "Notification settings have not synced; will retry.")
            }
        }
    }

    /// Whether a registration leaves this phone ringing over VoIP: the Hub
    /// took call_mode voip and can send pushes (APNs configured). An older
    /// Hub says nothing of how calls go, so its acceptance of voip counts.
    nonisolated static func callsReady(_ request: PushDeviceRequest, _ result: PushDeviceResult) -> Bool {
        request.callMode == "voip" && result.voip == true && result.supported && result.configured
            && (result.callDelivery ?? "voip") == "voip" && result.callReregister != true
    }

    /// Sends an answer typed into a question's notification, once, to the
    /// question it answers; says so when it was answered elsewhere or could
    /// not be sent. The app may have been started just for this.
    @discardableResult
    public func answer(_ reply: NotificationReply) async -> NotificationReply.Outcome {
        await loadWithoutUI()
        var failure: (any Error)? = HubError(error: "not_found", message: "workspace not found")
        if let one = knownSession(reply.workspace) {
            failure = nil
            // One more try after a moment when the network dropped: the key
            // keeps the two from becoming two answers.
            for attempt in 0..<2 {
                do {
                    try await one.hub.answer(reply.task, question: reply.question, body: reply.text, idempotencyKey: reply.key)
                    failure = nil
                    break
                } catch {
                    failure = error
                    guard attempt == 0, NotificationReply.outcome(of: error) == .failed else { break }
                    try? await Task.sleep(for: .seconds(1))
                }
            }
            if failure == nil { Task { await one.refresh() } }
        }
        let outcome = NotificationReply.outcome(of: failure)
        if let words = NotificationReply.words(outcome) {
            await (notifier as? SystemNotifier)?.tell(words, workspace: reply.workspace)
        }
        return outcome
    }

    public func receiveRemoteNotice(_ route: RemoteNoticeRoute) async -> Bool {
        guard let one = knownSession(route.workspace) else { return false }
        if let call = route.callId, declinedCalls.contains(route.workspace + "|" + call) { return false }
        desk.onScreen = onScreen
        let show = await desk.receiveRemote(route, session: one, active: active)
        // Something new came: the widgets' count may have changed.
        reloadWidgets()
        if route.callId != nil { Task { await refreshIncomingCalls() } }
        return show
    }

    /// What the system lets the app do now and then while it is not in
    /// front: look at every workspace once, and announce what is new.
    public func refreshInBackground() async {
        // Started by the system for this: the proxy set in Settings is in
        // force before anything is asked here too.
        await loadWithoutUI()
        var all = Array(sessions.values)
        if let current = session, sessions[current.id] == nil { all.append(current) }
        for one in all {
            await one.restore()
            await one.refresh()
            await announce(one)
        }
        // A token that changed while nothing was on screen reaches the Hub.
        await syncPushDevices()
        reloadWidgets()
    }

    /// Reads the workspaces once when the system runs the app without its
    /// UI, with the proxy set in Settings in force first. Calls that come
    /// meanwhile wait for the same read.
    func loadWithoutUI() async {
        guard !workspacesLoaded else { return }
        if let loading = loadingWithoutUI { return await loading.value }
        let loading = Task {
            await applyProxy()
            await loadWorkspaces()
            workspacesLoaded = true
        }
        loadingWithoutUI = loading
        await loading.value
        loadingWithoutUI = nil
    }

    /// Opens the workspace that was on screen last, or leaves the welcome
    /// page up.
    public func start(restoring: Bool) async {
        guard !started else { return }
        // The proxy set in Settings is in force before anything is asked.
        await applyProxy()
        // A read begun while the app was woken in the background finishes
        // first, so the two do not make a workspace's session twice.
        if let loading = loadingWithoutUI { await loading.value }
        if restoring { await loadWorkspaces() }
        started = true
        workspacesLoaded = true
        Task { await shareWithWidgets() }
        // What was set for voice on another device: here without asking.
        Task { await syncVoice() }
        Task { await syncPushDevices() }
        if let pending = pendingOpen {
            pendingOpen = nil
            await open(workspace: pending.workspace, page: pending.page)
        }
    }

    /// Reads the workspaces joined and shows the one chosen last.
    private func loadWorkspaces() async {
        guard let book = doors.book else { return }
        workspaces = await book.all()
        for record in workspaces where sessions[record.id] == nil {
            guard let hub = await book.hub(of: record.id) else { continue }
            let session = doors.session(record, hub)
            sessions[record.id] = session
            watch(session)
        }
        // One whose token is gone cannot be opened: it is not listed.
        workspaces = workspaces.filter { sessions[$0.id] != nil }
        let chosen = await book.selected()
        session = chosen.flatMap { sessions[$0] } ?? workspaces.first.flatMap { sessions[$0.id] }
    }

    public func enterDemo() {
        router.reset()
        let demo = doors.demo()
        watch(demo)
        session = demo
    }

    /// Joins the workspace a link leads to and shows it. The ones joined
    /// before stay.
    public func join(link: String) async throws {
        guard let book = doors.book else {
            throw JoinFailure(message: L("这里不能加入工作区。", "A workspace cannot be joined here."))
        }
        let record: WorkspaceRecord
        do {
            record = try await book.join(link: link)
        } catch JoinError.notALink {
            throw JoinFailure(message: L("这不是添加设备的链接。它应该像 https://你的工作区/c/myco_pair_…", "This is not an \"add a device\" link. It looks like https://your-workspace/c/myco_pair_…"))
        } catch JoinError.refused(let reason) {
            throw JoinFailure(message: L("工作区没有接受这个链接：\(reason)", "The workspace did not accept this link: \(reason)"))
        } catch JoinError.unreachable(let detail) {
            // Not a bad link: the workspace did not answer.
            throw JoinFailure(
                message: L("暂时连不上这个工作区，或者它响应太慢。", "Cannot reach this workspace right now, or it is answering too slowly."),
                advice: L("链接还没用掉，等一下再点「加入」。一直这样的话，看看手机的网络，或者到设置 ›「代理」里看看。",
                          "The link was not used up: tap Join again in a moment. If it keeps happening, check this phone's network, or look at Settings › Proxy."),
                detail: detail)
        }
        guard let hub = await book.hub(of: record.id) else {
            throw JoinFailure(message: L("加入了，但没能保存在这台设备上。", "Joined, but it could not be saved on this device."))
        }
        // Joined again: a new session, with the new sign-in.
        let joined = doors.session(record, hub)
        sessions[record.id] = joined
        watch(joined)
        workspaces = await book.all().filter { sessions[$0.id] != nil }
        await show(record.id)
        await syncPushDevices()
    }

    /// Puts another workspace on screen.
    public func switchTo(_ id: String) async {
        guard id != session?.id, sessions[id] != nil else { return }
        await show(id)
    }

    private func show(_ id: String) async {
        guard let next = sessions[id] else { return }
        router.reset()
        session = next
        recentWorkspaces = WorkspaceOrder.used(id, in: recentWorkspaces)
        UserDefaults.standard.set(recentWorkspaces, forKey: WorkspaceOrder.recentKey)
        await doors.book?.select(id)
        await shareWithWidgets()
    }

    // MARK: Home and Lock Screen widgets

    /// What the widgets were last given, to hand it over only on a change.
    private var sharedWithWidgets: String?
    private var widgetsReloadedAt = Date.distantPast

    /// Gives the widgets the workspace on screen (the one chosen last when
    /// the demo is up; none when nothing is joined) with the preview
    /// setting and language, then has them read again.
    func shareWithWidgets() async {
        guard let book = doors.book else { return }
        var id = session.flatMap { sessions[$0.id] != nil ? $0.id : nil }
        if id == nil, !workspaces.isEmpty { id = await book.selected() }
        let language = UserDefaults.standard.string(forKey: AppLanguage.defaultsKey) ?? "system"
        let name = id.flatMap { one in workspaces.first { $0.id == one } }.map(Workspaces.displayName(of:))
        let key = [id ?? "-", name ?? "", notifications.showsPreview ? "1" : "0", language].joined(separator: "|")
        guard key != sharedWithWidgets else { return }
        sharedWithWidgets = key
        await book.shareWithWidgets(id, showsPreview: notifications.showsPreview, language: language)
        reloadWidgets(force: true)
    }

    /// Has the widgets read again: at once when what they show changed,
    /// else at most once a minute (the system counts reloads asked from
    /// the background against their budget).
    func reloadWidgets(force: Bool = false) {
        guard doors.book != nil, force || Date().timeIntervalSince(widgetsReloadedAt) > 60 else { return }
        widgetsReloadedAt = Date()
        WidgetCenter.shared.reloadAllTimelines()
    }

    /// The workspaces opened on this device, most recent first.
    private var recentWorkspaces = UserDefaults.standard.stringArray(forKey: WorkspaceOrder.recentKey) ?? []

    /// The other workspaces, in the switcher at the bottom of the lists:
    /// those with something new first, then the most recently used.
    public func quickWorkspaces(limit: Int = 3) -> [WorkspaceRecord] {
        let order = WorkspaceOrder.others(workspaces.map(\.id), current: session?.id, recent: recentWorkspaces) { unread(in: $0) > 0 }
        let byID = Dictionary(workspaces.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        return Array(order.compactMap { byID[$0] }.prefix(limit))
    }

    /// The Chats rows pinned to the top, per workspace (kept on this device).
    private var pinnedChats: [String: [String]] = [:]

    public func pinnedChats(in workspace: String) -> [String] {
        pinnedChats[workspace] ?? ChatPins.load(workspace: workspace)
    }

    public func setPinned(_ pinned: Bool, chat id: String, in workspace: String) {
        let next = ChatPins.setting(id, pinned: pinned, in: pinnedChats(in: workspace))
        pinnedChats[workspace] = next
        ChatPins.save(next, workspace: workspace)
    }

    /// Gives a workspace another name on this device.
    public func rename(_ id: String, to name: String) async {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, let book = doors.book else { return }
        await book.rename(id, to: name)
        workspaces = await book.all().filter { sessions[$0.id] != nil }
        sessions[id]?.rename(name)
        await shareWithWidgets()
    }

    /// Leaves a workspace. When it was the one on screen, another takes
    /// its place; with none left, the welcome page.
    public func leave(_ id: String) async {
        if id == Self.demoID {
            router.reset()
            session = workspaces.first.flatMap { sessions[$0.id] }
            return
        }
        // The console sign-out also revokes server devices if it is reachable.
        if let hub = sessions[id]?.hub { try? await hub.revokePushDevice() }
        remoteConfigured.remove(id)
        pushRevoked.remove(id)
        pushStatus[id] = nil
        await doors.book?.leave(id)
        await doors.forget(id)
        desk.forget(id)
        setIcon(nil, for: id)
        sessions[id] = nil
        workspaces.removeAll { $0.id == id }
        guard session?.id == id else { return }
        router.reset()
        if let next = workspaces.first {
            await show(next.id)
        } else {
            session = nil
            await shareWithWidgets()
        }
    }

    public func leaveWorkspace() async {
        if let session { await leave(session.id) }
    }

    // MARK: The workspaces off screen

    /// What a workspace is called on this device.
    public func name(of record: WorkspaceRecord) -> String {
        sessions[record.id]?.name ?? Workspaces.displayName(of: record)
    }

    /// How many conversations of a workspace hold something unread.
    public func unread(in id: String) -> Int {
        sessions[id]?.unreadCount ?? 0
    }

    /// How a workspace is drawn on this device: chosen in its panel, else
    /// a colour of its own.
    public func icon(of id: String) -> WorkspaceIcon {
        _ = iconsChanged
        if let kept = iconCache[id] { return kept }
        let icon = WorkspaceIcons.load(id) ?? .standard(for: id)
        iconCache[id] = icon
        return icon
    }

    /// The photo a workspace is drawn with, when one was chosen.
    public func photo(of id: String) -> UIImage? {
        guard icon(of: id).photo else { return nil }
        if let kept = photoCache[id] { return kept }
        let photo = WorkspaceIcons.photo(id)
        photoCache[id] = photo
        return photo
    }

    /// Keeps the icon chosen for a workspace (nil: its own again).
    public func setIcon(_ icon: WorkspaceIcon?, photo: Data? = nil, for id: String) {
        WorkspaceIcons.save(icon, photo: photo, for: id)
        iconCache[id] = nil
        photoCache[id] = nil
        iconsChanged += 1
    }

    /// Counts icon changes: what draws one is drawn again.
    private var iconsChanged = 0
    @ObservationIgnored private var iconCache: [String: WorkspaceIcon] = [:]
    @ObservationIgnored private var photoCache: [String: UIImage] = [:]

    /// Whether a workspace could be reached the last time it was asked.
    public func problem(in id: String) -> String? {
        sessions[id]?.problem
    }

    /// Something new came in a workspace that is not on screen.
    public var unreadElsewhere: Bool {
        workspaces.contains { $0.id != session?.id && unread(in: $0.id) > 0 }
    }

    /// How often the workspaces off screen are looked at.
    public static let othersInterval: Duration = .seconds(60)

    /// Looks at the workspaces off screen once: what is new there shows as
    /// a dot on the way to them.
    public func refreshOthers() async {
        let others = workspaces.compactMap { $0.id == session?.id ? nil : sessions[$0.id] }
        await withTaskGroup(of: Void.self) { group in
            for other in others {
                group.addTask {
                    await other.restore()
                    await other.refresh()
                }
            }
        }
    }

    /// Keeps looking at them, while the app is in front.
    public func watchOthers() async {
        while !Task.isCancelled {
            await refreshOthers()
            try? await Task.sleep(for: Self.othersInterval)
        }
    }
}

/// The top of the app: the workspace on screen, or the welcome page.
public struct AppRootView: View {
    let model: AppModel
    /// A place to open at launch (see `Router.open(spec:)`).
    let initialRoute: String?
    /// Whether to open the workspace joined earlier.
    let restoring: Bool
    /// A link to join with at launch (for trying the app from a script).
    let joinLink: String?

    @AppStorage("myco-appearance") private var appearance = "system"
    @AppStorage(AppLanguage.defaultsKey) private var language = "system"

    public init(model: AppModel, initialRoute: String? = nil, restoring: Bool = true, joinLink: String? = nil) {
        self.model = model
        self.initialRoute = initialRoute
        self.restoring = restoring
        self.joinLink = joinLink
    }

    public var body: some View {
        Group {
            if let session = model.session {
                // A new workspace is a new tree: nothing of the last one stays.
                WorkspaceRoot().environment(session).id(session.id)
            } else if model.started {
                WelcomeScreen()
            } else {
                MycoColor.bg.ignoresSafeArea()
            }
        }
        .environment(model)
        .environment(model.router)
        .alert(L("Agent 来电", "Agent calling"), isPresented: Binding(get: { model.incoming != nil }, set: { if !$0 { model.incoming = nil } }), presenting: model.incoming) { offered in
            Button(L("接听", "Answer")) { Task { await model.acceptIncoming(offered) } }
            Button(L("拒接", "Decline"), role: .cancel) { Task { await model.declineIncoming(offered) } }
        } message: { offered in
            Text(L("\(offered.request.agent) 想讨论任务。通话仅供咨询；回答和审批请在 App 中确认。", "\(offered.request.agent) wants to discuss a task. This call is consultation only; answer or approve in the App."))
        }
        .preferredColorScheme(appearance == "dark" ? .dark : appearance == "light" ? .light : nil)
        // Strings are picked when a view is built: rebuild on a new language.
        .id(language)
        .task {
            await model.start(restoring: restoring)
            if let joinLink, !joinLink.isEmpty { try? await model.join(link: joinLink) }
            if let initialRoute { model.router.open(spec: initialRoute) }
        }
        // A widget's tap (`myco://open?...`): only a joined workspace opens.
        .onOpenURL { url in
            guard let link = WidgetLink(url) else { return }
            Task { await model.open(link) }
        }
    }
}

/// A workspace's pages, with its agents' own names in messages read as
/// their names, links that open their chats (as on the desktop).
struct WorkspaceRoot: View {
    @Environment(WorkspaceSession.self) private var session
    @Environment(Router.self) private var router
    @State private var names: AgentNames?

    var body: some View {
        let current = Self.names(in: session)
        RootView()
            .environment(\.agentNames, names)
            .environment(\.openURL, OpenURLAction { url in
                guard let agent = AgentNames.agent(in: url) else { return .systemAction }
                router.sheet = nil
                router.push(.agent(agent, focus: nil))
                return .handled
            })
            .onAppear { names = AgentNames(current) }
            .onChange(of: current) { _, value in names = AgentNames(value) }
    }

    /// Its agents and shells (not computers, machines or people), by own name.
    static func names(in session: WorkspaceSession) -> [String: String] {
        var out: [String: String] = [:]
        for agent in session.statuses.map(\.agent) where [.agent, .shell].contains(Naming.kind(of: agent)) {
            out[agent.name] = session.displayName(of: agent.name)
        }
        return out
    }
}

/// The three tabs, each with its own stack of pages.
struct RootView: View {
    @Environment(Router.self) fileprivate var router
    @Environment(AppModel.self) private var app
    @Environment(WorkspaceSession.self) fileprivate var session
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        @Bindable var router = router
        TabView(selection: Binding(get: { router.tab }, set: { router.select($0) })) {
            // The system's tab bar is hidden: each tab's first page carries
            // the app's own, one row across (`AppTabBar`).
            NavigationStack(path: $router.chatsPath) {
                ChatsScreen().routed()
            }
            .tag(AppTab.chats)

            NavigationStack(path: $router.projectsPath) {
                ProjectsScreen().routed()
            }
            .tag(AppTab.projects)

            NavigationStack(path: $router.workbenchPath) {
                WorkbenchScreen().routed()
            }
            .tag(AppTab.workbench)
        }
        .tint(MycoColor.fg)
        .sheet(item: $router.sheet, onDismiss: { router.sheetGone() }) { sheet in
            switch sheet {
            case .workspace: WorkspaceSheet()
            case .memberCard(let name): MemberCardSheet(name: name)
            case .addAgent: AddAgentSheet()
            case .invite(let project): AddAgentSheet(project: project)
            case .newProject: NewProjectSheet()
            case .addToProject(let project): AddToProjectSheet(project: project)
            case .importSession(let project): ImportSessionSheet(project: project)
            case .addComputer(let project): AddComputerSheet(project: project)
            case .superagent: SuperagentSetupSheet()
            case .superagentChat(let name):
                NavigationStack {
                    AgentScreen(name: name).routed()
                        .toolbar {
                            ToolbarItem(placement: .topBarLeading) {
                                Button { router.sheet = nil } label: { Image(systemName: "xmark") }
                                    .accessibilityLabel(L("关闭", "Close"))
                                    .accessibilityIdentifier("superagent.close")
                            }
                        }
                }
                .presentationDetents([.large])
            case .export(let agent, let project): ExportSheet(agent: agent, project: project)
            case .handover(let agent, let back): HandoverSheet(agent: agent, backID: back)
            case .files(let agent, let project): ChatFilesSheet(agent: agent, project: project)
            case .pinAddress(let agent): PinAddressSheet(agent: agent)
            case .goal(let agent, let project): GoalSheet(agent: agent, project: project)
            case .wakes(let agent): WakesSheet(agent: agent)
            case .background(let key): ChatBackgroundSheet(key: key)
            }
        }
        .fullScreenCover(item: $router.page) { page in
            PageScreen(id: page.id)
        }
        // Who my superagent is (the orb in the tab bar), and what waits
        // for me, now and then.
        .task(id: session.id) {
            while !Task.isCancelled {
                await session.superagent.load()
                try? await Task.sleep(for: .seconds(60))
            }
        }
        // A call that is on, while its own chat is not the page in front:
        // a strip across the top says how it goes, mutes, hangs up, and
        // leads back to that chat.
        // (Above the pages, not over them: an inset at the top would lie
        // on the navigation bar, which does not move for it.)
        .modifier(CallStripAbove(ongoing: app.ongoing.flatMap { $0.call.state != .ended && !callIsInFront($0) ? $0 : nil }))
        // A call keeps the screen on, ends when the app is left (the
        // microphone is not this app's in the background), and is put
        // away when it is over.
        .onChange(of: app.ongoing?.call.state, initial: true) { _, state in
            UIApplication.shared.isIdleTimerDisabled = state != nil && state != .ended
            if state == .ended { app.callEnded() }
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .background && !app.hasSystemCall { app.hangUp() }
        }
        // Refresh only while the app is in front.
        .task(id: scenePhase) {
            if scenePhase == .active { await session.run() }
        }
        // The workspaces off screen are looked at now and then, to say
        // when something new came there.
        .task(id: scenePhase) {
            if scenePhase == .active { await app.watchOthers() }
        }
        .task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !Task.isCancelled {
                await app.renewIncomingCallPresence()
                try? await Task.sleep(for: .seconds(5))
            }
        }
        .task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !Task.isCancelled {
                await app.refreshIncomingCalls()
                try? await Task.sleep(for: .seconds(5))
            }
        }
        .task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !Task.isCancelled {
                await app.syncPushDevices()
                try? await Task.sleep(for: .seconds(20))
            }
        }
        .onChange(of: scenePhase, initial: true) { _, phase in
            // In front, what is on screen is seen and is not announced.
            app.active = phase == .active
        }
    }
}

extension RootView {
    /// The call's own chat is the page in front: its bar is there, above
    /// the input, and no strip is needed.
    fileprivate func callIsInFront(_ ongoing: AppModel.OngoingCall) -> Bool {
        guard ongoing.workspace == session.id, router.sheet == nil, router.page == nil else { return false }
        switch router.front {
        case .agent(let name, _): return name == ongoing.agent
        case .project(let name): return session.project(name).flatMap { session.coordinator(of: $0) } == ongoing.agent
        default: return false
        }
    }
}

/// Puts the call's strip above everything else, pages and their top bars
/// included; its colour runs up under the status bar.
private struct CallStripAbove: ViewModifier {
    let ongoing: AppModel.OngoingCall?

    func body(content: Content) -> some View {
        VStack(spacing: 0) {
            if let ongoing {
                CallStrip(ongoing: ongoing)
                    .background(MycoColor.call.ignoresSafeArea(edges: .top))
                    .transition(.move(edge: .top).combined(with: .opacity))
            }
            content
        }
        .animation(.snappy(duration: 0.25), value: ongoing?.id)
    }
}

/// A voice call that goes on while another page is in front: how it goes
/// and with whom (a tap goes back to that chat), mute, hang up. The
/// desktop app's chip in the top bar.
struct CallStrip: View {
    let ongoing: AppModel.OngoingCall
    @Environment(AppModel.self) private var app
    @Environment(Router.self) private var router
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        let call = ongoing.call
        HStack(spacing: 10) {
            Button {
                Task {
                    // (its workspace first, when another one is on screen)
                    if ongoing.workspace != session.id { await app.switchTo(ongoing.workspace) }
                    router.show([.agent(ongoing.agent, focus: nil)], in: .chats)
                }
            } label: {
                HStack(spacing: 8) {
                    VoiceMatrix(mode: Self.mode(of: call), cols: 7, rows: 5, pitch: 3, color: .white, levels: { [weak call] in
                        guard let levels = call?.levels, levels.available else { return .unknown }
                        return SoundLevels(available: true, input: levels.input, output: levels.output)
                    })
                    Text(VoiceWords.state(of: call) + " · " + ongoing.name).font(.footnote.weight(.medium)).lineLimit(1)
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).opacity(0.7)
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(L("\(VoiceWords.state(of: call))，和 \(ongoing.name) 语音聊天，回到对话", "\(VoiceWords.state(of: call)), voice chat with \(ongoing.name): back to the chat"))
            .accessibilityIdentifier("call.strip")
            Button {
                call.setMuted(!call.muted)
            } label: {
                Image(systemName: call.muted ? "mic.slash.fill" : "mic.fill").font(.footnote.weight(.semibold))
                    .frame(width: 44, height: 36).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(call.muted ? L("取消静音", "Unmute") : L("静音", "Mute"))
            .accessibilityIdentifier("call.strip.mute")
            Button {
                call.hangUp()
            } label: {
                Image(systemName: "phone.down.fill").font(.footnote.weight(.semibold))
                    .frame(width: 44, height: 28)
                    .background(MycoColor.red, in: Capsule())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(L("挂断", "Hang up"))
            .accessibilityIdentifier("call.strip.hangup")
        }
        .foregroundStyle(.white)
        .padding(.leading, 16).padding(.trailing, 10)
        .frame(height: 40)
        .background(MycoColor.call)
    }

    /// What the call's small picture shows.
    static func mode(of call: VoiceCall) -> VoiceMatrix.Mode {
        switch call.state {
        case .connecting, .ended: return .connecting
        case .listening: return call.muted ? .muted : .listening
        case .thinking: return .thinking
        case .speaking: return .speaking
        }
    }
}

/// How a voice call goes, in a word.
enum VoiceWords {
    @MainActor
    static func state(of call: VoiceCall) -> String {
        switch call.state {
        case .connecting, .ended: return L("正在接通…", "Connecting…")
        case .listening: return call.muted ? L("已静音", "Muted") : L("在听", "Listening")
        case .thinking: return L("在想", "Thinking")
        case .speaking: return L("在说", "Speaking")
        }
    }
}

extension View {
    /// The pages a tab's stack can show.
    func routed() -> some View {
        navigationDestination(for: Route.self) { route in
            Group {
                switch route {
                case .project(let name): ProjectScreen(name: name)
                case .agent(let name, let focus): AgentScreen(name: name, focus: focus)
                case .exchange(let agent, let other, let focus): ExchangeScreen(agent: agent, other: other, focus: focus)
                case .projectInfo(let name): ProjectInfoScreen(name: name)
                case .automations: AutomationsScreen()
                case .apps: AppsScreen()
                case .members: MembersScreen()
                case .workflows: WorkflowsScreen()
                case .workflow(let id): WorkflowScreen(id: id)
                case .workflowRun(let id): WorkflowRunScreen(id: id)
                case .draft(let project): DraftConversationScreen(project: project)
                }
            }
            // A pushed page takes the whole screen: no tab bar under its input.
            .toolbar(.hidden, for: .tabBar)
        }
    }
}

/// The current workspace's face at the top left of every tab: tap to switch
/// workspaces, join another, or open settings.
struct WorkspaceButton: View {
    @Environment(Router.self) private var router
    @Environment(AppModel.self) private var app
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        // Only the one on screen, alone up here: switching is at the bottom,
        // where the thumb is (`WorkspaceSwitcher`). Small badges beside this
        // one were tapped for it, and opened the panel instead.
        Button {
            router.sheet = .workspace
        } label: {
            WorkspaceBadge(id: session.id, name: session.name, size: 28)
                .overlay(alignment: .topTrailing) {
                    if app.unreadElsewhere {
                        Circle().fill(MycoColor.unread).frame(width: 9, height: 9)
                            .overlay { Circle().stroke(MycoColor.bg, lineWidth: 1.5) }
                            .offset(x: 3, y: -3)
                            .accessibilityIdentifier("workspace.elsewhere")
                    }
                }
        }
        .accessibilityLabel(
            app.unreadElsewhere
                ? L("工作区：\(session.name)，别的工作区有新消息", "Workspace: \(session.name). Something new in another workspace")
                : L("工作区：\(session.name)", "Workspace: \(session.name)"))
        .accessibilityIdentifier("workspace.button")
        .sensoryFeedback(.selection, trigger: session.id)
    }
}

/// The workspaces, at the left end of the tab bar: a tap opens a menu of
/// them (those with something new first), and a tap there switches. The
/// panel to rename, join or leave is the menu's last line.
struct WorkspaceSwitcher: View {
    @Environment(Router.self) private var router
    @Environment(AppModel.self) private var app
    @Environment(WorkspaceSession.self) private var session

    var body: some View {
        let others = app.quickWorkspaces(limit: .max)
        Menu {
            Section {
                ForEach(others) { record in
                    let unread = app.unread(in: record.id)
                    Button {
                        Task { await app.switchTo(record.id) }
                    } label: {
                        Text(app.name(of: record))
                        if unread > 0 { Text(L("\(unread) 条新消息", "\(unread) new")) }
                    }
                    .accessibilityIdentifier("workspace.to")
                }
                Button {} label: {
                    Label(session.name, systemImage: "checkmark")
                }
                .accessibilityIdentifier("workspace.current")
            }
            Button {
                router.sheet = .workspace
            } label: {
                Label(L("管理工作区", "Manage workspaces"), systemImage: "slider.horizontal.3")
            }
            .accessibilityIdentifier("workspace.manage")
        } label: {
            VStack(spacing: 3) {
                WorkspaceBadge(id: session.id, name: session.name, size: 24)
                    .frame(height: 26)
                    .overlay(alignment: .topTrailing) {
                        if app.unreadElsewhere {
                            Circle().fill(MycoColor.unread).frame(width: 9, height: 9)
                                .overlay { Circle().stroke(MycoColor.bg, lineWidth: 1.5) }
                                .offset(x: 4, y: -3)
                        }
                    }
                Text(session.name)
                    .font(.system(size: 11))
                    .lineLimit(1)
                    .padding(.horizontal, 4)
            }
            .foregroundStyle(MycoColor.muted)
            .frame(maxWidth: .infinity, minHeight: 54)
            .contentShape(Rectangle())
        }
        .accessibilityLabel(
            app.unreadElsewhere
                ? L("切换工作区，现在是 \(session.name)，别的工作区有新消息", "Switch workspace. Now \(session.name). Something new in another")
                : L("切换工作区，现在是 \(session.name)", "Switch workspace. Now \(session.name)"))
        .accessibilityIdentifier("workspace.switch")
    }
}

/// A workspace's face: the icon chosen for it on this device, else its
/// first letter on a colour of its own.
struct WorkspaceBadge: View {
    @Environment(AppModel.self) private var app
    let id: String
    let name: String
    let size: CGFloat

    var body: some View {
        WorkspaceIconView(icon: app.icon(of: id), photo: app.photo(of: id), name: name, size: size)
    }
}
