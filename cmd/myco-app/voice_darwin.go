//go:build darwin && !purego

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework Speech
#import <Foundation/Foundation.h>
#import <AVFoundation/AVFoundation.h>
#import <Speech/Speech.h>
#include <stdlib.h>
#include <math.h>

// A voice call's microphone and speaker. One audio engine does both, with
// the system's voice processing on (echo cancellation, noise suppression,
// automatic gain): what the assistant says is played through the same
// engine, so it is taken out of what the microphone hears, and the person
// can cut in while it talks. What is heard goes to Apple's speech
// recognition (on this Mac when it can), or to Go as PCM for the explicitly
// selected cloud recognizer. System recognition restarts after pauses for as
// long as the call is on. Text goes to Go (mycoVoiceHeard), the end of what
// was queued to play (mycoVoicePlayed), the end of the call (mycoVoiceEnded).

extern void mycoVoiceHeard(char *text, int final);
extern void mycoVoicePlayed(void);
extern void mycoVoiceActivity(int active);
extern void mycoVoiceEnded(char *err);
extern void mycoVoiceReady(unsigned long long callID, char *err);
extern void mycoVoicePCM(float *samples, int count, int rate, unsigned long long callID);

static AVAudioEngine *vEngine;
static AVAudioPlayerNode *vPlayer;
static AVAudioFormat *vPlayFormat;
static SFSpeechRecognizer *vRecognizer;
static SFSpeechAudioBufferRecognitionRequest *vRequest;
static SFSpeechRecognitionTask *vTask;
static NSObject *vLock;
static BOOL vOn, vPCM;
static unsigned long long vCallID;
static NSUInteger vLaunch;
// Activity is measured only on echo-cancelled microphone input. Otherwise
// recognition text remains the interruption signal (do not hear our own voice).
static BOOL vActivityEnabled, vVoiceActive;
static double vHotSeconds, vQuietSeconds;
// Words to listen for (names, terms) during this call.
static NSArray<NSString *> *vHints;
// How loud the microphone and the speaker are (root mean square of the
// latest buffer) and when each was measured: the App's call picture moves
// with them (mycoVoiceLevels). Written on audio threads, read from Go: a
// stale or torn float only makes one frame of the picture a little off.
static volatile float vInRMS, vOutRMS;
static volatile double vInAt, vOutAt;

static float vRMS(AVAudioPCMBuffer *b) {
	if (!b.floatChannelData || !b.frameLength) return 0;
	const float *x = b.floatChannelData[0];
	NSUInteger stride = b.format.isInterleaved ? b.format.channelCount : 1;
	double p = 0;
	for (AVAudioFrameCount i = 0; i < b.frameLength; i++) { double v = x[i * stride]; p += v * v; }
	return (float)sqrt(p / b.frameLength);
}

// The levels now; one not measured in the last 0.25 s (nothing playing,
// the call over) is 0.
static void mycoVoiceLevels(float *in, float *out) {
	double now = [NSDate timeIntervalSinceReferenceDate];
	*in = (vOn && now - vInAt < 0.25) ? vInRMS : 0;
	*out = (vOn && now - vOutAt < 0.25) ? vOutRMS : 0;
}

// The words to listen for (names, terms), newline-separated from Go, as
// the recognizer's contextual strings; nil for none. (Retained.)
static NSArray<NSString *> *vHintsFrom(const char *hints) {
	if (!hints || !*hints) return nil;
	NSArray<NSString *> *kept = nil;
	@autoreleasepool {
		NSString *all = [NSString stringWithUTF8String:hints];
		NSMutableArray<NSString *> *out = [NSMutableArray array];
		for (NSString *w in [all componentsSeparatedByString:@"\n"]) {
			if ([w length]) [out addObject:w];
		}
		if ([out count]) kept = [[NSArray alloc] initWithArray:out];
	}
	return kept;
}

// Buffers queued and not yet played, and which flush they belong to (a
// flush makes the older ones not count).
static int vPending;
static int vGeneration;
// A cut-off reply fades out for a few tens of milliseconds before it stops:
// stopping in mid-wave makes a pop. vFading is the fade under way (0: none).
static int vFade, vFading;

// One recognition session on the running microphone; the next starts when
// it ends (a pause), while the call is on. (Main queue.)
static void vSession(void) {
	if (!vOn) return;
	SFSpeechAudioBufferRecognitionRequest *req = [[SFSpeechAudioBufferRecognitionRequest alloc] init];
	req.shouldReportPartialResults = YES;
	if (@available(macOS 13, *)) req.addsPunctuation = YES;
	if (vHints) req.contextualStrings = vHints;
	if (@available(macOS 10.15, *)) {
		if (vRecognizer.supportsOnDeviceRecognition) req.requiresOnDeviceRecognition = YES;
	}
	@synchronized(vLock) {
		if (vRequest) { [vRequest endAudio]; [vRequest release]; }
		vRequest = req;
	}
	if (vTask) { [vTask release]; vTask = nil; }
	vTask = [[vRecognizer recognitionTaskWithRequest:req resultHandler:^(SFSpeechRecognitionResult *result, NSError *error) {
		BOOL final = result && [result isFinal];
		NSString *text = result ? [[result bestTranscription] formattedString] : nil;
		if ([text length]) mycoVoiceHeard((char *)[text UTF8String], final ? 1 : 0);
		if (!error && !final) return;
		if (error) NSLog(@"myco voice: recognition ended: %@", error);
		dispatch_async(dispatch_get_main_queue(), ^{
			if (vOn && vTask && req == vRequest) vSession();
		});
	}] retain];
}

static void vTeardown(void) {
	vOn = NO;
	if (vEngine) {
		[vEngine stop];
		[[vEngine inputNode] removeTapOnBus:0];
		if (vPlayer) [vPlayer removeTapOnBus:0];
	}
	@synchronized(vLock) {
		vActivityEnabled = NO;
		vVoiceActive = NO;
		vHotSeconds = vQuietSeconds = 0;
		if (vRequest) { [vRequest endAudio]; [vRequest release]; vRequest = nil; }
	}
	if (vTask) { [vTask cancel]; [vTask release]; vTask = nil; }
	vFading = 0;
	if (vPlayer) { [vPlayer stop]; [vPlayer release]; vPlayer = nil; }
	if (vPlayFormat) { [vPlayFormat release]; vPlayFormat = nil; }
	if (vEngine) { [vEngine release]; vEngine = nil; }
	if (vRecognizer) { [vRecognizer release]; vRecognizer = nil; }
	vPending = 0;
	vGeneration++;
}

static void vStartError(BOOL pcm, unsigned long long callID, char *error) {
 if (pcm) mycoVoiceReady(callID,error); else mycoVoiceEnded(error);
}

static void vStartOnMain(NSString *loc, BOOL pcm, unsigned long long callID) {
	if (!vLock) vLock = [[NSObject alloc] init];
	vTeardown();
	vPCM = pcm;
	vCallID = callID;
	if (!pcm) vRecognizer = [[SFSpeechRecognizer alloc] initWithLocale:[NSLocale localeWithLocaleIdentifier:loc]];
	if (!pcm && (!vRecognizer || ![vRecognizer isAvailable])) { mycoVoiceEnded("unavailable"); return; }
	vEngine = [[AVAudioEngine alloc] init];
	AVAudioInputNode *input = [vEngine inputNode];
	NSError *err = nil;
	// Echo cancellation and noise suppression: before the formats are read.
	if (@available(macOS 10.15, *)) {
		vActivityEnabled = [input setVoiceProcessingEnabled:YES error:&err];
		if (!vActivityEnabled) {
			NSLog(@"myco voice: voice processing unavailable: %@", err);
			err = nil;
		}
	}
	if (pcm && !vActivityEnabled) { vTeardown(); vStartError(pcm,callID,"unavailable"); return; }
	AVAudioFormat *inFormat = [input outputFormatForBus:0];
	NSLog(@"myco voice: microphone %@", inFormat);
	// With voice processing on, the microphone gives several channels (the
	// processed voice first); speech recognition hears nothing in that, so
	// it gets the first channel alone, as float mono.
	AVAudioFormat *mono = [[AVAudioFormat alloc] initWithCommonFormat:AVAudioPCMFormatFloat32 sampleRate:inFormat.sampleRate channels:1 interleaved:NO];
	[input installTapOnBus:0 bufferSize:1024 format:inFormat block:^(AVAudioPCMBuffer *buffer, AVAudioTime *when) {
		AVAudioPCMBuffer *out = nil;
		if (buffer.format.channelCount != 1 || buffer.format.commonFormat != AVAudioPCMFormatFloat32) {
			if (!buffer.floatChannelData) return;
			out = [[AVAudioPCMBuffer alloc] initWithPCMFormat:mono frameCapacity:buffer.frameLength];
			out.frameLength = buffer.frameLength;
			const float *src = buffer.floatChannelData[0];
			NSUInteger stride = buffer.format.isInterleaved ? buffer.format.channelCount : 1;
			float *dst = out.floatChannelData[0];
			for (AVAudioFrameCount i = 0; i < buffer.frameLength; i++) dst[i] = src[i * stride];
		}
		int activity = -1;
		@synchronized(vLock) {
			AVAudioPCMBuffer *heard = out ? out : buffer;
			vInRMS = vRMS(heard);
			vInAt = [NSDate timeIntervalSinceReferenceDate];
			if (vActivityEnabled && heard.floatChannelData && heard.frameLength) {
				const float *samples = heard.floatChannelData[0];
				NSUInteger stride = heard.format.isInterleaved ? heard.format.channelCount : 1;
				double power = 0;
				for (AVAudioFrameCount i = 0; i < heard.frameLength; i++) {
					double x = samples[i * stride];
					power += x * x;
				}
				power /= heard.frameLength;
				double duration = heard.frameLength / heard.format.sampleRate;
				if (power >= 0.0004) { vHotSeconds += duration; vQuietSeconds = 0; }
				else if (power < 0.0001) { vQuietSeconds += duration; vHotSeconds = 0; }
				else { vHotSeconds = 0; vQuietSeconds = 0; }
				if (!vVoiceActive && vHotSeconds >= 0.04) { vVoiceActive = YES; activity = 1; }
				if (vVoiceActive && vQuietSeconds >= 0.12) { vVoiceActive = NO; activity = 0; }
			}
			if (vRequest) [vRequest appendAudioPCMBuffer:heard];
			if (vOn && vPCM && vCallID == callID && heard.floatChannelData) mycoVoicePCM(heard.floatChannelData[0], (int)heard.frameLength, (int)heard.format.sampleRate, callID);
		}
		if (activity >= 0 && vCallID == callID) mycoVoiceActivity(activity);
		if (out) [out release];
	}];
	[mono release];
	// The assistant's voice: 24 kHz mono from Go, mixed into the output.
	vPlayer = [[AVAudioPlayerNode alloc] init];
	[vEngine attachNode:vPlayer];
	vPlayFormat = [[AVAudioFormat alloc] initWithCommonFormat:AVAudioPCMFormatFloat32 sampleRate:24000 channels:1 interleaved:NO];
	[vEngine connect:vPlayer to:[vEngine mainMixerNode] format:vPlayFormat];
	// What the voice plays, as it plays: its level for the call picture.
	[vPlayer installTapOnBus:0 bufferSize:1024 format:vPlayFormat block:^(AVAudioPCMBuffer *buffer, AVAudioTime *when) {
		vOutRMS = vRMS(buffer);
		vOutAt = [NSDate timeIntervalSinceReferenceDate];
	}];
	vOn = YES;
	[vEngine prepare];
	if (![vEngine startAndReturnError:&err]) { vTeardown(); vStartError(pcm,callID,"microphone"); return; }
	[vPlayer play];
	if (!pcm) vSession(); else mycoVoiceReady(callID,NULL);
}

static void mycoVoiceStart(const char *locale, const char *hints, int pcm, unsigned long long callID) {
	NSString *loc = [[NSString alloc] initWithUTF8String:locale];
	NSArray<NSString *> *words = vHintsFrom(hints);
	dispatch_async(dispatch_get_main_queue(), ^{
		NSUInteger launch = ++vLaunch;
		if (vHints) [vHints release];
		vHints = words;
		void (^mic)(void) = ^{
			[AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
				dispatch_async(dispatch_get_main_queue(), ^{
					if (launch == vLaunch) {
						if (granted) vStartOnMain(loc, pcm != 0, callID);
						else vStartError(pcm!=0,callID,"mic-denied");
					}
					[loc release];
				});
			}];
		};
		if (pcm) mic();
		else [SFSpeechRecognizer requestAuthorization:^(SFSpeechRecognizerAuthorizationStatus status) {
			if (status == SFSpeechRecognizerAuthorizationStatusAuthorized) mic();
			else {
				dispatch_async(dispatch_get_main_queue(), ^{
					if (launch == vLaunch) mycoVoiceEnded("speech-denied");
					[loc release];
				});
			}
		}];
	});
}

// Change recognition only; keep the AEC engine and player running.
static void mycoVoiceSystem(const char *locale, unsigned long long callID) {
	NSString *loc = [[NSString alloc] initWithUTF8String:locale];
	dispatch_async(dispatch_get_main_queue(), ^{
		NSUInteger launch = vLaunch;
		[SFSpeechRecognizer requestAuthorization:^(SFSpeechRecognizerAuthorizationStatus status) {
			dispatch_async(dispatch_get_main_queue(), ^{
				if (launch == vLaunch && vOn && vCallID == callID) {
					if (status != SFSpeechRecognizerAuthorizationStatusAuthorized) mycoVoiceReady(callID,"speech-denied");
					else {
						vRecognizer = [[SFSpeechRecognizer alloc] initWithLocale:[NSLocale localeWithLocaleIdentifier:loc]];
						if (!vRecognizer || ![vRecognizer isAvailable]) mycoVoiceReady(callID,"unavailable");
						else {
							@synchronized(vLock) { vPCM = NO; vVoiceActive = NO; vHotSeconds = vQuietSeconds = 0; }
							vSession();
							mycoVoiceReady(callID,NULL);
						}
					}
				}
				[loc release];
			});
		}];
	});
}

// Queues samples (16-bit little-endian mono at rate Hz) to be played.
static void mycoVoicePlay(const short *samples, int count, int rate) {
	if (count <= 0) return;
	NSData *data = [[NSData alloc] initWithBytes:samples length:(NSUInteger)count * 2];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (!vOn || !vPlayer || rate != 24000) { [data release]; return; }
		if (vFading) vCut(); // a new reply: the old one stops now, at full volume again
		AVAudioPCMBuffer *buf = [[AVAudioPCMBuffer alloc] initWithPCMFormat:vPlayFormat frameCapacity:(AVAudioFrameCount)count];
		buf.frameLength = (AVAudioFrameCount)count;
		const short *in = (const short *)[data bytes];
		float *out = buf.floatChannelData[0];
		for (int i = 0; i < count; i++) out[i] = (float)in[i] / 32768.0f;
		[data release];
		int gen = vGeneration;
		vPending++;
		[vPlayer scheduleBuffer:buf completionHandler:^{
			dispatch_async(dispatch_get_main_queue(), ^{
				if (gen != vGeneration) return;
				if (--vPending == 0) mycoVoicePlayed();
			});
		}];
		[buf release];
		if (![vPlayer isPlaying]) [vPlayer play];
	});
}

static void vCut(void) {
	vFading = 0;
	if (vPlayer) { [vPlayer stop]; vPlayer.volume = 1; [vPlayer play]; }
}

// Stops what is playing and drops what is queued (the person cut in).
static void mycoVoiceFlush(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		vGeneration++;
		vPending = 0;
		if (!vPlayer) return;
		int fade = vFading = ++vFade;
		vPlayer.volume = 0.4;
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 20 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
			if (vFading == fade && vPlayer) vPlayer.volume = 0.1;
		});
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 45 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
			if (vFading == fade) vCut();
		});
	});
}

static void mycoVoiceStop(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ ++vLaunch; vTeardown(); });
}
*/
import "C"

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/myco-ai/myco/internal/console"
	"github.com/myco-ai/myco/internal/oscap"
)

// macVoice is the Mac's microphone and speaker for voice calls.
type macVoice struct {
	mu         sync.Mutex
	ev         console.VoiceEvents
	pcm        func([]byte)
	converter  oscap.PCM16Converter
	generation uint64
	ready      chan error
}

var theVoice = &macVoice{}

// The call picture moves with the Mac's levels.
var _ console.VoiceLevels = (*macVoice)(nil)

func init() { voiceAudio = theVoice }

func (m *macVoice) Start(lang string, ev console.VoiceEvents) error {
	return m.start(context.Background(), lang, ev, nil)
}
func (m *macVoice) StartPCM(ctx context.Context, lang string, ev console.VoiceEvents, pcm func([]byte)) error {
	return m.start(ctx, lang, ev, pcm)
}
func (m *macVoice) start(ctx context.Context, lang string, ev console.VoiceEvents, pcm func([]byte)) error {
	m.mu.Lock()
	m.ev = ev
	m.pcm = pcm
	m.converter = oscap.PCM16Converter{}
	m.generation++
	generation := m.generation
	var ready chan error
	if pcm != nil {
		ready = make(chan error, 1)
	}
	m.ready = ready
	m.mu.Unlock()
	cs := C.CString(lang)
	defer C.free(unsafe.Pointer(cs))
	var hints []string
	if h, ok := ev.(console.VoiceHints); ok {
		hints = h.Hints()
	}
	ch := C.CString(strings.Join(hints, "\n"))
	defer C.free(unsafe.Pointer(ch))
	mode := 0
	if pcm != nil {
		mode = 1
	}
	C.mycoVoiceStart(cs, ch, C.int(mode), C.ulonglong(generation))
	if ready != nil {
		if e := awaitVoiceStart(ctx, ready); e != nil {
			m.stopStart(generation)
			return e
		}
	}
	return nil
}

func (m *macVoice) Play(pcm []byte, rate int) {
	n := len(pcm) / 2
	if n == 0 {
		return
	}
	C.mycoVoicePlay((*C.short)(unsafe.Pointer(&pcm[0])), C.int(n), C.int(rate))
}

func (m *macVoice) Flush() { C.mycoVoiceFlush() }

// Levels is how loud the microphone and the speaker are now (console.VoiceLevels).
func (m *macVoice) Levels() (in, out float64) {
	var i, o C.float
	C.mycoVoiceLevels(&i, &o)
	return float64(i), float64(o)
}

func (m *macVoice) Stop() {
	m.mu.Lock()
	m.ev = nil
	m.pcm = nil
	m.generation++
	m.mu.Unlock()
	C.mycoVoiceStop()
}

func (m *macVoice) events() console.VoiceEvents {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ev
}

func awaitVoiceStart(ctx context.Context, ready <-chan error) error {
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	select {
	case e := <-ready:
		return e
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("voice startup timed out")
	}
}
func (m *macVoice) readyResult(generation uint64, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if generation != m.generation || m.ready == nil {
		return
	}
	var e error
	if message != "" {
		e = errors.New(message)
	}
	select {
	case m.ready <- e:
	default:
	}
}
func (m *macVoice) stopStart(generation uint64) {
	m.mu.Lock()
	current := m.generation == generation
	m.mu.Unlock()
	if current {
		m.Stop()
	}
}
func (m *macVoice) UseSystemRecognition(ctx context.Context, lang string, ev console.VoiceEvents) error {
	m.mu.Lock()
	id := m.generation
	m.pcm = nil
	m.ready = make(chan error, 1)
	ready := m.ready
	m.mu.Unlock()
	cs := C.CString(lang)
	C.mycoVoiceSystem(cs, C.ulonglong(id))
	C.free(unsafe.Pointer(cs))
	return awaitVoiceStart(ctx, ready)
}
