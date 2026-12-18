package wsserver_test

import (
	"log"
	"net/http"

	"github.com/JasperEssien2/voxkit/stt/stttest"
	"github.com/JasperEssien2/voxkit/tts/ttstest"
	"github.com/JasperEssien2/voxkit/vad"
	"github.com/JasperEssien2/voxkit/vad/energy"
	"github.com/JasperEssien2/voxkit/wsserver"
)

// Mount any subset of endpoints on your own server. Swap the fakes for
// stt/deepgram, tts/elevenlabs, vad/silero, ... in production.
func Example() {
	newDetector := func() (vad.Detector, error) { return energy.New(energy.Config{}) }

	sttHandler, err := wsserver.NewSTTHandler(wsserver.STTConfig{
		Transcriber: stttest.Fixed("hello"),
		VAD:         &wsserver.VADOptions{NewDetector: newDetector},
	})
	if err != nil {
		log.Fatal(err)
	}
	ttsHandler, err := wsserver.NewTTSHandler(wsserver.TTSConfig{Synthesizer: &ttstest.Synthesizer{}})
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.Handle("/stt", sttHandler)
	mux.Handle("/tts", ttsHandler)
	_ = mux // http.ListenAndServe(":8080", mux)
}
