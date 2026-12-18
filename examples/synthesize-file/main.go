// Command synthesize-file turns text into a raw 16 kHz mono PCM16 file using
// only voxkit's TTS layer, streaming one request per sentence over a single
// provider connection.
//
//	DEEPGRAM_API_KEY=... go run ./examples/synthesize-file -provider deepgram -out hello.pcm "Hello there. How are you?"
//	ELEVENLABS_API_KEY=... ELEVENLABS_VOICE_ID=... go run ./examples/synthesize-file -provider elevenlabs "Hi!"
//
// Play the result with: ffplay -f s16le -ar 16000 -ch_layout mono hello.pcm
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/JasperEssien2/voxkit/phrase"
	"github.com/JasperEssien2/voxkit/tts"
	deepgramtts "github.com/JasperEssien2/voxkit/tts/deepgram"
	elevenlabstts "github.com/JasperEssien2/voxkit/tts/elevenlabs"
)

func main() {
	provider := flag.String("provider", "deepgram", "deepgram or elevenlabs")
	out := flag.String("out", "speech.pcm", "output file")
	flag.Parse()
	text := strings.Join(flag.Args(), " ")
	if strings.TrimSpace(text) == "" {
		log.Fatal("usage: synthesize-file [-provider deepgram|elevenlabs] [-out file] text...")
	}
	synthesizer, err := newSynthesizer(*provider)
	if err != nil {
		log.Fatal(err)
	}
	file, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	var buffer phrase.Buffer
	sentences := append(buffer.Push(text), buffer.Flush()...)
	requests := make(chan tts.Request, len(sentences))
	for _, sentence := range sentences {
		requests <- tts.Request{Text: sentence, CreatedAt: time.Now()}
	}
	close(requests)

	var total time.Duration
	err = synthesizer.SynthesizeStream(context.Background(), requests, func(chunk tts.Audio) error {
		if chunk.Finalized {
			fmt.Printf("done: %q\n", chunk.Text)
			return nil
		}
		total += chunk.Duration
		_, err := file.Write(chunk.Data)
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %s of audio to %s\n", total.Round(time.Millisecond), *out)
}

func newSynthesizer(provider string) (tts.StreamSynthesizer, error) {
	switch provider {
	case "deepgram":
		return deepgramtts.NewSynthesizer(deepgramtts.Config{APIKey: os.Getenv("DEEPGRAM_API_KEY")}, nil), nil
	case "elevenlabs":
		return elevenlabstts.NewSynthesizer(elevenlabstts.Config{
			APIKey: os.Getenv("ELEVENLABS_API_KEY"), VoiceID: os.Getenv("ELEVENLABS_VOICE_ID"),
			Model: "eleven_flash_v2_5",
		}, nil)
	default:
		return nil, fmt.Errorf("unknown provider %q", provider)
	}
}
