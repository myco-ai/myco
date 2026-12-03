package console

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/oscap"
)

// The choice is local to this computer, like its microphone. Calls keep
// their echo-cancelled native recognition until that engine exposes PCM.
func (b *Backend) listenDictation(start context.Context, lang string, h *Hearing) (func(), error) {
	if err := start.Err(); err != nil {
		return nil, err
	}
	choice := b.voiceState().config().InputRecognition
	if choice == "system" || b.CaptureSpeech == nil {
		return b.Listen(lang, h)
	}
	key := b.ttsKey("doubao")
	notice := "doubao-no-key"
	if key != "" {
		stop, err := b.listenDoubao(start, h, key)
		if err == nil {
			return stop, nil
		}
		if start.Err() != nil {
			return nil, start.Err()
		}
		notice = "doubao-start-failed"
		var oe *oscap.Error
		if errors.As(err, &oe) && oe.Code == oscap.CodeServiceNotEnabled {
			notice = "doubao-service-disabled"
		}
	}
	h.mu.Lock()
	h.notice = notice
	h.seq++
	h.wake()
	h.mu.Unlock()
	return b.Listen(lang, h)
}

func (b *Backend) listenDoubao(start context.Context, h *Hearing, key string) (func(), error) {
	// This lifetime belongs to the listening, not its short HTTP request.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	stopStart := context.AfterFunc(start, cancel)
	defer stopStart()
	s, err := dialDoubaoStream(ctx, key, h.Hints, h.Heard)
	if err != nil {
		cancel()
		return nil, err
	}
	abort := func() { cancel(); s.conn.CloseNow() }
	// Confirm the service before opening the microphone: some accounts
	// reject the initial request inside the websocket, after HTTP succeeded.
	// One silent 200 ms frame also supports servers that answer only audio.
	startCtx, endStart := context.WithTimeout(ctx, 5*time.Second)
	defer endStart()
	if err = s.Send(startCtx, make([]byte, 6400)); err == nil {
		select {
		case <-s.ready:
		case <-s.done:
			err = s.err
		case <-startCtx.Done():
			err = startCtx.Err()
		}
	} else {
		// A rejection frame can race our priming write. Prefer the server's
		// classified error over the consequent closed-pipe error.
		select {
		case <-s.done:
			if s.err != nil {
				err = s.err
			}
		case <-startCtx.Done():
		}
	}
	if err != nil {
		abort()
		return nil, err
	}
	select {
	case <-s.done:
		abort()
		if s.err != nil {
			return nil, s.err
		}
		h.End("") // silence is an ordinary end, not a service failure
		return func() {}, nil
	default:
	}
	chunks := make(chan []byte, 32)
	overflow := make(chan struct{}, 1)
	stopCapture, err := b.CaptureSpeech(ctx, func(pcm []byte) {
		select {
		case chunks <- append([]byte(nil), pcm...):
		default:
			select {
			case overflow <- struct{}{}:
			default:
			}
		}
	})
	if err != nil {
		abort()
		return nil, err
	}
	stopping := make(chan struct{})
	var once sync.Once
	stop := func() { once.Do(func() { stopCapture(); close(stopping) }) }
	go func() {
		defer abort()
		defer stop()
		var pending []byte
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		send := func(all bool) error {
			for len(pending) >= 6400 || all && len(pending) > 0 {
				n := min(len(pending), 6400)
				writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Second)
				err := s.Send(writeCtx, pending[:n])
				cancelWrite()
				if err != nil {
					return err
				}
				pending = pending[n:]
			}
			return nil
		}
		fail := func() { h.End("doubao-disconnected") }
		for {
			select {
			case pcm := <-chunks:
				pending = append(pending, pcm...)
				if err := send(false); err != nil {
					fail()
					return
				}
			case <-tick.C:
				if err := send(true); err != nil {
					fail()
					return
				}
			case <-stopping:
				// Native capture has stopped; send its last buffered samples
				// before asking for the recognizer's final revision.
				for len(chunks) > 0 {
					pending = append(pending, <-chunks...)
				}
				if err := send(true); err != nil {
					fail()
					return
				}
				endCtx, end := context.WithTimeout(ctx, 3*time.Second)
				err := s.Close(endCtx)
				end()
				if err != nil {
					fail()
				} else {
					h.End("")
				}
				return
			case <-s.done:
				if s.err != nil {
					fail()
				} else {
					h.End("")
				}
				return
			case <-overflow:
				fail()
				return
			case <-ctx.Done():
				fail()
				return
			}
		}
	}()
	return stop, nil
}
