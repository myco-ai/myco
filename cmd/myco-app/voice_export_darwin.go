//go:build darwin && !purego

package main

// #include <stdlib.h>
import "C"
import "unsafe"

// What the recognizer heard so far in this utterance.
//
//export mycoVoiceHeard
func mycoVoiceHeard(text *C.char, final C.int) {
	if ev := theVoice.events(); ev != nil && text != nil {
		ev.Heard(C.GoString(text), final != 0)
	}
}

// Everything queued to play has been played.
//
//export mycoVoicePlayed
func mycoVoicePlayed() {
	if ev := theVoice.events(); ev != nil {
		ev.Played()
	}
}

// The microphone stopped: err is a reason ("speech-denied", "mic-denied",
// "unavailable", "microphone") or nil.
//
//export mycoVoiceEnded
func mycoVoiceEnded(err *C.char) {
	ev := theVoice.events()
	if ev == nil {
		return
	}
	msg := ""
	if err != nil {
		msg = C.GoString(err)
	}
	ev.Ended(msg)
}

//export mycoVoiceActivity
func mycoVoiceActivity(active C.int) {
	if ev := theVoice.events(); ev != nil {
		if activity, ok := ev.(interface{ SpeechActivity(bool) }); ok {
			activity.SpeechActivity(active != 0)
		}
	}
}

//export mycoVoicePCM
func mycoVoicePCM(samples *C.float, count C.int, rate C.int, callID C.ulonglong) {
	if samples == nil || count <= 0 || count > 65536 {
		return
	}
	m := theVoice
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pcm == nil || m.generation != uint64(callID) {
		return
	}
	// Conversion consumes the C buffer synchronously; the nonblocking receiver
	// owns its copied PCM before the audio tap returns.
	pcm := m.converter.Convert(unsafe.Slice((*float32)(unsafe.Pointer(samples)), int(count)), int(rate))
	if len(pcm) > 0 {
		m.pcm(pcm)
	}
}

//export mycoVoiceReady
func mycoVoiceReady(callID C.ulonglong, message *C.char) {
	text := ""
	if message != nil {
		text = C.GoString(message)
	}
	theVoice.readyResult(uint64(callID), text)
}
