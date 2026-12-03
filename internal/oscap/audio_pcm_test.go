package oscap

import (
	"context"
	"encoding/binary"
	"testing"
)

type pcmCaptureFixture struct{ stopped bool }

func (*pcmCaptureFixture) Sources(context.Context) ([]AudioSource, error) { return nil, nil }
func (b *pcmCaptureFixture) Capture(_ context.Context, source string, emit func([]float32, int)) (func(), error) {
	samples := make([]float32, 480)
	for i := range samples {
		samples[i] = 2
	}
	emit(samples[:240], 48000)
	emit(samples[240:], 48000)
	return func() { b.stopped = true }, nil
}

func TestCapturePCMResamplesWithoutAFile(t *testing.T) {
	old := audioBackend()
	t.Cleanup(func() { SetAudio(old) })
	b := &pcmCaptureFixture{}
	SetAudio(b)
	var got []byte
	stop, err := CapturePCM(context.Background(), "mic", func(pcm []byte) { got = append(got, pcm...) })
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if len(got) != 320 || !b.stopped {
		t.Fatalf("samples=%d stopped=%v", len(got)/2, b.stopped)
	}
	for i := 0; i < len(got); i += 2 {
		if binary.LittleEndian.Uint16(got[i:]) != 32767 {
			t.Fatal("PCM clipping or byte order changed")
		}
	}
}
