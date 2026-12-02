# Testing myco on an Android phone

An Android 8.0 or newer phone can be installed from a Mac with a USB data cable.
The APK is a development preview, not a claim of complete iOS feature parity.

## Connect and authorize

1. Install Google's [SDK Platform Tools](https://developer.android.com/tools/releases/platform-tools)
   for macOS, unzip them, and put their directory on `PATH`. Android Studio's SDK
   Manager can also install them. Check `adb version`.
2. On the phone, open Settings and tap **Build number** seven times to enable
   Developer options (the exact location varies by manufacturer).
3. Enable **USB debugging**, connect the unlocked phone with a data cable, and
   allow USB debugging from this Mac on the phone. Only allow computers you trust.
4. Run `adb devices`. Its state must be `device`. For `unauthorized`, unlock the
   phone and accept its prompt. For an empty list, check the cable, USB mode and
   connection. A charging-only cable will not work.

The helper does not install Platform Tools, enable debugging or accept the
phone's trust prompt on your behalf.

## Install without removing data

Download the APK from a trusted build or build it using `android/README.md`.
From the repository root:

```sh
android/tools/install-device.sh /absolute/path/to/myco.apk
# With multiple connected phones/emulators, specify the intended device:
android/tools/install-device.sh /absolute/path/to/myco.apk PHONE_SERIAL
```

The helper uses `adb install -r` to update in place. It refuses an ambiguous or
unauthorized destination and never uninstalls the existing app. Open **myco** on
the phone after installation. To join, obtain an **Add another device** link from
your existing client; treat it as a credential and do not paste it into public
logs or screenshots. The phone must be able to reach the workspace URL: a Mac's
`localhost` or `127.0.0.1` address refers to the phone itself when used there.

Android requires compatible signing and version codes for an update. Local and
CI debug builds may use different certificates; CI's temporary debug certificate
does not guarantee updates across builds. If Android reports a signing mismatch
or downgrade, stop and obtain a compatible APK. Do not uninstall to work around
it: uninstalling removes local credentials, drafts and app data. Stable public
updates require a fixed release signing identity and increasing version codes.

## First physical-device checks

- Join, switch workspaces, send and receive, background and reopen with an unsent
  draft, and try the system keyboard with multiline Chinese and English text.
- Try **Voice input**, cancel once, then recognize a phrase and review the draft
  before sending. Test the installed provider's microphone permission refusal
  and language/network behavior; emulator-scripted results do not establish them.
- Attach a photo/file and save a document exported by an app. Check the phone's
  document provider and file-opening application.
- Verify light/dark appearance, large system font and keyboard insets on the
  actual screen. Remote desktop additionally needs a real sharing host.

Turn USB debugging off or revoke this Mac's debugging authorization when no longer
needed. Connecting a phone alone does not mean these checks have been completed.
