# myco iOS App Privacy Policy

For the myco iOS app. Last updated: December 15, 2026.

**We collect no data about you.** myco is open source ([github.com/myco-ai/myco](https://github.com/myco-ai/myco)). The app has no analytics, ads, crash reporting or tracking of any kind; its developers receive none of your messages, files, accounts or usage.

**Where your data goes:**

- **The workspace you connect to.** Messages, files, projects and pages are stored on the myco workspace (hub) that you or your team run yourselves; apart from the notification and voice services below, the app talks only to it. The workspace is the responsibility of its administrator, who can read its database.
- **This device.** The workspace address and sign-in credential are kept in the system keychain; settings, chat backgrounds and the little data pages keep for themselves are in the app's own storage. Deleting the app deletes them.
- **Remote notifications (optional).** When you enable notifications, the app registers with Apple Push Notification service (APNs) and sends its device token, the local workspace identifier, and delivery preferences (such as muted conversations and quiet hours) to each workspace you joined. A configured workspace sends alerts through Apple; its APNs signing key stays on that server. Alerts carry routing metadata so a tap can open an existing conversation. Turn notifications off to request device registration removal; changes need a connection to that workspace. Registrations expire without renewal, and revoking the personal console credential invalidates its registration. APNs delivery is not guaranteed. Incoming agent-call alerts do not open the microphone: you must open the App and choose Answer.
- **Voice.** The app listens only after you tap the microphone or start a voice chat. Speech is turned into text by Apple's speech recognition: on the device where the device supports it, otherwise by Apple (see Apple's privacy policy). The model and speech service a voice chat uses (for example Doubao speech) are the ones you enter in Settings: the text of what you say, and the text to be read out, go directly to those services with your own keys. With multi-device sync on, those settings and keys are also kept on your workspace.
- **Proxy.** When you set a proxy in Settings, the app reaches the workspace and voice services through it.

**Permissions:** the camera (photos to send to agents), the photo library (saving pictures), the microphone and speech recognition (dictation, voice chat), the local network (a workspace or proxy on your network), and notifications are asked for only when you use those features.

**Children:** myco is not directed at children under 13.

**Contact:** please open an issue on [GitHub](https://github.com/myco-ai/myco/issues).
