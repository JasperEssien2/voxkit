// Command voice-server exposes voxkit over WebSockets: /stt (with server-side
// VAD), /tts and /vad. Mount only the endpoints a product needs.
//
//	DEEPGRAM_API_KEY=... go run ./examples/voice-server -addr :8080
//
// With -fake the server uses voxkit's in-memory fakes, so clients can be built
// and tested without any API keys.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/JasperEssien2/voxkit/logging"
	"github.com/JasperEssien2/voxkit/stt"
	deepgramstt "github.com/JasperEssien2/voxkit/stt/deepgram"
	"github.com/JasperEssien2/voxkit/stt/stttest"
	"github.com/JasperEssien2/voxkit/tts"
	deepgramtts "github.com/JasperEssien2/voxkit/tts/deepgram"
	"github.com/JasperEssien2/voxkit/tts/ttstest"
	"github.com/JasperEssien2/voxkit/vad"
	"github.com/JasperEssien2/voxkit/vad/energy"
	"github.com/JasperEssien2/voxkit/wsserver"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	fake := flag.Bool("fake", false, "use in-memory fake providers")
	token := flag.String("token", os.Getenv("VOICE_SERVER_TOKEN"), "optional bearer token clients must send")
	flag.Parse()

	logger := logging.FromSlog(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	shared := wsserver.Config{
		Logger:      logger,
		CheckOrigin: func(*http.Request) bool { return true }, // tighten for production
		Authorize: func(r *http.Request) error {
			if *token == "" || r.Header.Get("Authorization") == "Bearer "+*token || r.URL.Query().Get("token") == *token {
				return nil
			}
			return errors.New("invalid token")
		},
	}

	transcriber, synthesizer := providers(*fake, logger)
	detectorFactory := func() (vad.Detector, error) { return energy.New(energy.Config{}) }

	sttHandler, err := wsserver.NewSTTHandler(wsserver.STTConfig{
		Config: shared, Transcriber: transcriber,
		VAD: &wsserver.VADOptions{NewDetector: detectorFactory},
		OnTranscript: func(sessionID string, event stt.Event) {
			if final, ok := event.(stt.TranscribedFinalized); ok && final.CompleteTranscript.Text != "" {
				logger.Info("turn transcribed", "session_id", sessionID, "text", final.CompleteTranscript.Text)
			}
		},
	})
	must(err)
	ttsHandler, err := wsserver.NewTTSHandler(wsserver.TTSConfig{
		Config: shared, Synthesizer: synthesizer, Audio: wsserver.AudioFormat{SampleRate: 16000, Channels: 1},
	})
	must(err)
	vadHandler, err := wsserver.NewVADHandler(wsserver.VADConfig{
		Config: shared, VAD: wsserver.VADOptions{NewDetector: detectorFactory},
	})
	must(err)

	mux := http.NewServeMux()
	mux.Handle("/stt", sttHandler)
	mux.Handle("/tts", ttsHandler)
	mux.Handle("/vad", vadHandler)
	log.Printf("voice server listening on %s (stt, tts, vad)", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

func providers(fake bool, logger logging.Logger) (stt.Transcriber, tts.StreamSynthesizer) {
	if fake {
		return &stttest.Transcriber{Transcribe: func(_ string, data []byte) (string, error) {
			return fmt.Sprintf("(fake transcript of %d bytes)", len(data)), nil
		}}, &ttstest.Synthesizer{ChunkBytes: 3200}
	}
	key := strings.TrimSpace(os.Getenv("DEEPGRAM_API_KEY"))
	if key == "" {
		log.Fatal("DEEPGRAM_API_KEY is required (or pass -fake)")
	}
	return deepgramstt.NewTranscriber(deepgramstt.Config{APIKey: key, SmartFormat: true, Punctuate: true}, logger),
		deepgramtts.NewSynthesizer(deepgramtts.Config{APIKey: key}, logger)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
