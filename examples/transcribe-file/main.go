// Command transcribe-file transcribes a raw 16 kHz mono PCM16 file using only
// voxkit's VAD and STT layers: the energy detector finds speech turns and the
// chosen provider transcribes each one.
//
//	DEEPGRAM_API_KEY=... go run ./examples/transcribe-file -provider deepgram speech.pcm
//	ELEVENLABS_API_KEY=... go run ./examples/transcribe-file -provider elevenlabs speech.pcm
//
// Convert any audio file with: ffmpeg -i in.mp3 -f s16le -ac 1 -ar 16000 speech.pcm
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/JasperEssien2/voxkit/audio"
	"github.com/JasperEssien2/voxkit/stt"
	deepgramstt "github.com/JasperEssien2/voxkit/stt/deepgram"
	elevenlabsstt "github.com/JasperEssien2/voxkit/stt/elevenlabs"
	"github.com/JasperEssien2/voxkit/vad"
	"github.com/JasperEssien2/voxkit/vad/energy"
)

func main() {
	provider := flag.String("provider", "deepgram", "deepgram or elevenlabs")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: transcribe-file [-provider deepgram|elevenlabs] file.pcm")
	}
	pcm, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	transcriber, err := newTranscriber(*provider)
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	detector, _ := energy.New(energy.Config{})
	turnConfig := vad.DefaultTurnConfig()
	turnConfig.EndTurnSilenceDuration = 700 * time.Millisecond
	segmenter, err := vad.NewSegmenter(detector, turnConfig)
	if err != nil {
		log.Fatal(err)
	}

	speechCh := make(chan stt.Speech, 16)
	go func() {
		defer close(speechCh)
		framer, _ := audio.NewFramer(audio.FramerConfig{SampleRate: 16000})
		frames := framer.Push(pcm, time.Now())
		frames = append(frames, framer.Flush(true)...)
		forward := func(events []vad.Event) {
			for _, event := range events {
				switch event := event.(type) {
				case vad.SpeechStartedEvent:
					speechCh <- stt.Chunk(event.SpeechTurnID, event.Frames...)
				case vad.SpeechResumedEvent:
					speechCh <- stt.Chunk(event.SpeechTurnID, event.Frames...)
				case vad.EndTurnEvent:
					speechCh <- stt.FinalizeTurn(event.SpeechTurnID)
				}
			}
		}
		for _, frame := range frames {
			events, err := segmenter.Process(ctx, frame)
			if err != nil {
				log.Printf("vad: %v", err)
				continue
			}
			forward(events)
		}
		forward(segmenter.Flush())
	}()

	err = transcriber.TranscriptionStream(ctx, speechCh, func(event stt.Event) error {
		switch event := event.(type) {
		case stt.TranscribedFinalized:
			if event.CompleteTranscript.Text != "" {
				fmt.Printf("[turn %s] %s\n", event.ID, event.CompleteTranscript.Text)
			}
		case stt.TranscribedError:
			fmt.Printf("[turn %s] error: %s\n", event.ID, event.FailureMessage)
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}

func newTranscriber(provider string) (stt.Transcriber, error) {
	switch provider {
	case "deepgram":
		return deepgramstt.NewTranscriber(deepgramstt.Config{
			APIKey: os.Getenv("DEEPGRAM_API_KEY"), SmartFormat: true, Punctuate: true,
		}, nil), nil
	case "elevenlabs":
		return elevenlabsstt.NewTranscriber(elevenlabsstt.Config{APIKey: os.Getenv("ELEVENLABS_API_KEY")}, nil), nil
	default:
		return nil, fmt.Errorf("unknown provider %q", provider)
	}
}
