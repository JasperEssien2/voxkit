# voxkit

Building blocks for voice AI in Go: speech-to-text, text-to-speech, voice
activity detection, streaming LLM replies, decision models, and WebSocket
endpoints that expose the audio pieces to your own clients.

Use one piece or all of them. Each capability is a small interface with
swappable providers, so you can prototype a product idea against a fake,
switch from Deepgram to ElevenLabs with one line, or serve the whole stack
over a WebSocket without writing protocol code.

```
module github.com/JasperEssien2/voxkit   (Go 1.25+)
```

## Contents

- [Install](#install)
- [Packages](#packages)
- [Audio format](#audio-format)
- [Speech-to-text](#speech-to-text)
- [Text-to-speech](#text-to-speech)
- [Voice activity detection](#voice-activity-detection)
- [LLM replies](#llm-replies)
- [Decisions](#decisions)
- [WebSocket server](#websocket-server)
- [Testing with fakes](#testing-with-fakes)
- [Silero VAD](#silero-vad)
- [Examples](#examples)
- [Development](#development)
- [License](#license)

## Install

```sh
go get github.com/JasperEssien2/voxkit
```

To work against a local checkout instead, add a `replace` directive to your
module's `go.mod`:

```
replace github.com/JasperEssien2/voxkit => ../voxkit
```

## Packages

Import only what you use. Each provider package pulls in its own SDK, so an
app links only the providers it imports. The ONNX runtime is linked only by
builds that use the `silero` tag.

| Package | What it gives you |
| --- | --- |
| `audio` | `Frame`, PCM16 helpers (duration, RMS, concat), and `Framer`, which cuts a byte stream into fixed-size frames |
| `stt` | The `Recognizer` (one-shot) and `Transcriber` (streaming) interfaces, `Speech` input, and transcript events |
| `stt/deepgram`, `stt/elevenlabs` | Providers implementing both shapes |
| `tts` | The `Synthesizer`, `StreamSynthesizer` and `VoiceLister` interfaces, plus retryable and empty-audio error helpers |
| `tts/deepgram`, `tts/elevenlabs` | Streaming synthesizers |
| `vad` | The `Detector` interface, the `TurnDetector` state machine, and `Segmenter`, which joins the two |
| `vad/energy` | A dependency-free RMS detector, good for prototypes and tests |
| `vad/silero` | The Silero neural detector (needs the `silero` build tag and the ONNX runtime) |
| `llm` | The provider-neutral `Model` interface (prompt, structured output, streaming) |
| `llm/openrouter` | An OpenRouter implementation of `llm.Model` |
| `llm/respond` | Turns a streaming LLM reply into speakable phrases |
| `decision` | The provider-neutral `Model` interface for decision models: typed questions in, probabilities out |
| `decision/openrouter` | An implementation of `decision.Model` for Jev and other models on OpenRouter's Decisions API |
| `phrase` | The sentence and clause buffer that `respond` uses, available on its own |
| `wsserver` | `http.Handler`s that serve STT, TTS and VAD over WebSockets |
| `elevenlabs/sttclient`, `elevenlabs/ttsclient` | Low-level ElevenLabs realtime WebSocket clients |
| `logging` | A minimal `Logger` interface, with `Default`, `New`, `FromSlog` and `Nop` |
| `stt/stttest`, `tts/ttstest`, `llm/llmtest`, `decision/decisiontest` | In-memory fakes that follow the real providers' protocols |

Every provider constructor takes an optional `logging.Logger`.

- **Default (`nil`)**: readable `key=value` lines on standard error at Info
  level. Set `VOXKIT_LOG_LEVEL=debug|info|error|off` to change it.
- **Your own logger**: anything with `Debug`, `Info` and `Error` methods that
  take a message and key/value pairs, or `logging.FromSlog(yourSlogLogger)`
 .
- **Silence**: pass `logging.Nop()`.

```go
logger := logging.FromSlog(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
synth, err := elevenlabs.NewSynthesizer(cfg, logger)
```

LLM response text is only logged at Debug level, since it can contain personal
data.

## Audio format

All audio is raw **PCM16, little-endian**. Providers default to **16 kHz
mono**, and each provider `Config` has `SampleRate` and `Channels` fields if
you need something else.

The exception is one-shot `Synthesize`, which can return an MP3 file instead: set
`Encoding: "mp3"` for Deepgram, or an `OutputFormat` such as `mp3_44100_64` for
ElevenLabs.

Use `audio.Framer` to turn arbitrary byte chunks (from a microphone, a file,
or a socket) into frames:

```go
framer, _ := audio.NewFramer(audio.FramerConfig{SampleRate: 16000}) // 32ms mono frames by default
frames := framer.Push(pcm, time.Now())
frames = append(frames, framer.Flush(true)...) // pad the last partial frame
```

## Speech-to-text

Pick the shape you need. Each provider implements both, and neither pulls in
the other's machinery.

For a complete clip (a voice note, an uploaded file), `Recognize` is one HTTP
request: PCM16 in, transcript out. No channels, turns or VAD:

```go
transcriber := deepgram.NewTranscriber(deepgram.Config{APIKey: os.Getenv("DEEPGRAM_API_KEY")}, nil)
transcript, err := transcriber.Recognize(ctx, pcm) // raw PCM16 at the configured sample rate
if stt.IsRetryable(err) {
	// rate limit, server error or timeout: safe to try again
}
fmt.Println(transcript.Text)
```

For live audio, a `Transcriber` reads `stt.Speech` items from a channel. Send
audio chunks for a turn, then finalize the turn. The provider reports interim and final
transcripts as it goes, and one `TranscribedFinalized` event with the full
text of each turn.

```go
transcriber := deepgram.NewTranscriber(deepgram.Config{
	APIKey:      os.Getenv("DEEPGRAM_API_KEY"),
	SmartFormat: true,
	Punctuate:   true,
}, nil) // or elevenlabs.NewTranscriber(elevenlabs.Config{APIKey: ...}, nil)

speechCh := make(chan stt.Speech, 16)
go func() {
	defer close(speechCh) // closing the channel ends the stream
	speechCh <- stt.Chunk("turn-1", frames...)
	speechCh <- stt.FinalizeTurn("turn-1")
}()

err := transcriber.TranscriptionStream(ctx, speechCh, func(event stt.Event) error {
	switch event := event.(type) {
	case stt.TranscribedInterim:
		fmt.Println("…", event.Transcript.Text)
	case stt.TranscribedFinalized:
		fmt.Println("turn:", event.CompleteTranscript.Text)
	case stt.TranscribedError:
		fmt.Println("turn failed:", event.FailureMessage) // the stream continues
	}
	return nil
})
```

`TranscriptionStream` returns after the channel is closed and every finalized
turn has been reported. A provider handles one turn at a time.

## Text-to-speech

For one-off synthesis, `Synthesize` returns the whole clip:

```go
synthesizer := deepgram.NewSynthesizer(deepgram.Config{APIKey: os.Getenv("DEEPGRAM_API_KEY")}, nil)
pcm, err := synthesizer.Synthesize(ctx, "Hello there.")
```

For low latency, `SynthesizeStream` keeps one provider connection open and
serves requests in order. Each request yields audio chunks and then one chunk
with `Finalized` set:

```go
requests := make(chan tts.Request, 8)
requests <- tts.Request{Text: "Hello there.", CreatedAt: time.Now()}
requests <- tts.Request{Text: "How can I help?", CreatedAt: time.Now()}
close(requests)

err := synthesizer.SynthesizeStream(ctx, requests, func(chunk tts.Audio) error {
	if chunk.Finalized {
		return nil // chunk.Text has finished playing out
	}
	return player.Write(chunk.Data)
})
```

To support barge-in, give requests a `Clear` channel and close it when the
user interrupts. The provider stops that request and emits a final chunk with
`Cleared` set.

ElevenLabs works the same way:

```go
synthesizer, err := elevenlabs.NewSynthesizer(elevenlabs.Config{
	APIKey:  os.Getenv("ELEVENLABS_API_KEY"),
	VoiceID: os.Getenv("ELEVENLABS_VOICE_ID"),
}, nil)
```

### Listing voices

Both providers implement `tts.VoiceLister`. `Voice.ID` is the value to
configure: `Config.Model` for Deepgram, `Config.VoiceID` for ElevenLabs.

```go
lister, err := elevenlabs.NewVoiceLister(elevenlabs.Config{APIKey: os.Getenv("ELEVENLABS_API_KEY")})
// or deepgram.NewVoiceLister(deepgram.Config{APIKey: os.Getenv("DEEPGRAM_API_KEY")})

voices, err := lister.ListVoices(ctx, tts.VoiceFilter{Language: "en", Gender: "female"})
for _, voice := range voices {
	fmt.Println(voice.ID, voice.Name, voice.Accent, voice.PreviewURL)
}
```

A synthesizer you already have can list voices too. `Language`, `Gender`,
`Accent` and `Search` work with both providers. `Category` is ElevenLabs only
and `IncludeOutdated` is Deepgram only; the other provider ignores them.

Errors marked with `tts.MarkRetryable` (such as dropped connections) can be
detected with `tts.IsRetryable`, so callers can retry the request.

## Voice activity detection

VAD has two layers:

1. A **`vad.Detector`** decides whether one frame is speech. Use
   `vad/energy` (simple, no dependencies) or `vad/silero` (accurate).
2. A **`vad.TurnDetector`** turns those decisions into speech turns. It is a
   pure state machine with no goroutines or clocks, so it is easy to test.

`vad.Segmenter` connects the two:

```go
detector, _ := energy.New(energy.Config{}) // threshold defaults to 0.02 RMS
segmenter, err := vad.NewSegmenter(detector, vad.DefaultTurnConfig())

err = segmenter.Run(ctx, frameCh, func(event vad.Event) error {
	switch event := event.(type) {
	case vad.SpeechStartedEvent:
		fmt.Println("speech started", event.SpeechTurnID)
	case vad.PauseEvent:
		fmt.Println("paused for", event.PauseDuration)
	case vad.EndTurnEvent:
		fmt.Println("turn ended after", event.SpeechDuration, "of speech")
	}
	return nil
})
```

The turn events are:

| Event | Fires when |
| --- | --- |
| `SpeechStartedEvent` | A turn has at least `MinSpeechDuration` of speech. Carries the first frames, including `SpeechPadDuration` of leading audio |
| `SpeechResumedEvent` | More speech for the active turn, with its frames |
| `PauseEvent` | `PauseDuration` of silence inside a turn. Useful for backchannels or starting LLM work early |
| `EndTurnEvent` | `EndTurnSilenceDuration` of silence. Set `RetainTurnAudio` to receive the whole turn's audio |

`vad.DefaultTurnConfig()` uses 150ms speech padding, 250ms minimum speech,
30s maximum segment, a 500ms pause and a 1s end-of-turn silence.

### VAD with STT

To transcribe each turn, forward the speech frames as `stt.Chunk` items and
each `EndTurnEvent` as `stt.FinalizeTurn`.
[`examples/transcribe-file`](examples/transcribe-file/main.go) does this
end to end. The WebSocket STT handler does it for you when you set
`STTConfig.VAD`.

## LLM replies

`llm/openrouter` implements `llm.Model`:

```go
model, err := openrouter.NewModel(openrouter.Config{
	APIKey: os.Getenv("OPENROUTER_API_KEY"),
	Model:  "openai/gpt-4o-mini",
})
reply, err := model.Prompt(ctx, llm.PromptRequest{
	SystemPrompt: "You are a concise assistant.",
	Prompt:       "Name three rivers.",
})
```

`llm/respond` streams a reply and splits it into phrases at sentence
boundaries, soft pauses, or a length limit. Each phrase can go straight to
TTS, so the first sentence is spoken before the model finishes:

```go
generator := respond.New(model,
	respond.WithSilenceMarker("[[SILENCE]]"), // optional: let the model choose not to answer
)

result, err := generator.Stream(ctx, llm.PromptRequest{
	SystemPrompt: "You are a warm voice assistant. Reply in plain spoken sentences.",
	Prompt:       transcript,
}, func(p respond.Phrase) error {
	requests <- tts.Request{Text: p.Text, CreatedAt: time.Now()}
	return nil
})
// result.Text is the full reply (or the text received before a failure).
// result.Silent is true when the model replied with the silence marker.
```

`respond.WithPhrasePolicy(minClauseRunes, maxPhraseRunes)` tunes how phrases
are split. The defaults are 24 and 80 runes.

### Web search

Set `WebSearch` on a `llm.PromptRequest` to let the model search the web while answering. `llm/openrouter` uses
OpenRouter's web search tool; `Config.WebSearchEngine` picks the engine, where `"native"` on a Gemini model searches
with Google. Searches are billed on top of the tokens.

```go
reply, err := model.Prompt(ctx, llm.PromptRequest{Prompt: "What changed in Go this year?", WebSearch: true})
```

### Generating files

`llm/openrouter.FileModel` implements `llm.FileModel`: the model writes and runs code in an isolated container on
OpenRouter, and voxkit downloads the files it leaves behind. It uses OpenRouter's shell tool, which is in beta.

```go
model, err := openrouter.NewFileModel(openrouter.FileConfig{
	APIKey:         os.Getenv("OPENROUTER_API_KEY"),
	Model:          "anthropic/claude-sonnet-4.5",
	AllowedDomains: []string{"pypi.org", "files.pythonhosted.org"}, // to install packages
})
files, err := model.GenerateFiles(ctx, llm.PromptRequest{
	Prompt: "A one page PDF about rivers.",
}, []string{"rivers.pdf"})
```

The sandbox is billed by the second on top of the tokens.

## Decisions

A decision model, such as
[Jev](https://openrouter.ai/blog/insights/what-is-jev/), does not write text.
You give it some state and typed questions, and it answers each with
probabilities. It suits the judgements a voice agent makes on every turn:

```go
model, err := openrouter.NewModel(openrouter.Config{ // decision/openrouter
	APIKey: os.Getenv("OPENROUTER_API_KEY"),
	Model:  "typesafe/jev-1.14",
}, nil)

response, err := model.Decide(ctx, decision.Request{
	State: transcript,
	Questions: map[string]decision.Question{
		"addressed": decision.Noul{Instructions: "The speaker is talking to the assistant."},
		"intent": decision.Choice{Options: map[string]string{
			"billing": "Charges, refunds or payments.",
			"other":   "Anything else.",
		}},
	},
})

addressed, err := response.Noul("addressed")
if err == nil && addressed.Probability < 0.5 {
	return nil // stay quiet
}
intent, err := response.Choice("intent")
```

| Question | Asks | Answer |
| --- | --- | --- |
| `Noul` | Is this true? | Probability of yes |
| `Choice` | Which option? | Winning option, probability of each, confidence |
| `Score` | Where on this scale? | Weighted score, probability of each level, confidence |
| `Box` | Where in this image? | Bounding box as fractions of the image (Jev 1.14+) |

Set `Request.Images` to ask about PNG or JPEG images. `decision.IsRetryable`
reports rate limits, server errors and dropped connections, and
`*openrouter.APIError` carries the status code. A question the provider
declines to answer makes its accessor return `decision.ErrRefused`.

## WebSocket server

`wsserver` turns the capabilities into WebSocket endpoints for browsers,
mobile apps or other services. Each handler is a plain `http.Handler`, so it
mounts on `net/http`, chi, echo, or gin (`gin.WrapH`). Mount only the
endpoints you need:

```go
shared := wsserver.Config{
	Authorize: func(r *http.Request) error { return checkToken(r) }, // runs before the upgrade
	Logger:    logging.FromSlog(slog.Default()),
}
newDetector := func() (vad.Detector, error) { return energy.New(energy.Config{}) }

sttHandler, err := wsserver.NewSTTHandler(wsserver.STTConfig{
	Config:      shared,
	Transcriber: transcriber,
	VAD:         &wsserver.VADOptions{NewDetector: newDetector}, // nil means the client sends "finalize"
})
ttsHandler, err := wsserver.NewTTSHandler(wsserver.TTSConfig{Config: shared, Synthesizer: synthesizer})
vadHandler, err := wsserver.NewVADHandler(wsserver.VADConfig{
	Config: shared,
	VAD:    wsserver.VADOptions{NewDetector: newDetector},
})

mux := http.NewServeMux()
mux.Handle("/stt", sttHandler)
mux.Handle("/tts", ttsHandler)
mux.Handle("/vad", vadHandler)
```

### Protocol

Binary frames carry PCM16 audio. Text frames carry JSON with a `type` field.
Every session opens with a server `ready` message. When the client sends
`stop`, the server finishes the work in flight, sends `done`, and closes
normally. Errors arrive as
`{"type":"error","message":…,"fatal":bool,"retryable":bool}`, and a fatal
error closes the connection.

| Endpoint | Client sends | Server sends |
| --- | --- | --- |
| `/stt` | Binary audio, `{"type":"finalize"}` (ends a turn in manual mode), `{"type":"stop"}` | `transcribed_interim`, `transcribed_success`, `transcribed_finalized`, `transcribed_error`, plus VAD events when VAD is on |
| `/vad` | Binary audio, `{"type":"stop"}` | `speech_started`, `speech_resumed`, `pause`, `end_turn` |
| `/tts` | `{"type":"speak","text":…,"id":…}`, `{"type":"clear"}` (barge-in), `{"type":"stop"}` | `speech_queued`, binary audio, `speech_done` (with `cleared`) |

TTS requests are synthesized in order, so binary audio received between a
request's first chunk and its `speech_done` belongs to that request. The
full message reference is in [`wsserver/doc.go`](wsserver/doc.go).

`wsserver.Config` also controls the origin check, read limit, write timeout,
ping interval, session IDs and connect/disconnect hooks.

To try it without API keys:

```sh
go run ./examples/voice-server -fake
```

## Testing with fakes

The `*test` packages provide in-memory providers that follow the real
protocols (turn order, finalize events, `Clear` handling), so code built on
voxkit can be unit tested without network calls:

```go
transcriber := stttest.Fixed("hello world")           // every turn transcribes to "hello world"
synthesizer := &ttstest.Synthesizer{ChunkBytes: 3200} // emits silence in 100ms chunks
model := llmtest.NewStreaming("Hi ", "there. ", "How can I help?")
decider := decisiontest.Fixed(map[string]decision.Answer{"addressed": decision.NoulAnswer{Probability: 0.9}})

// Afterwards, inspect what they received:
transcriber.Turns()    // turn IDs and the audio of each turn
synthesizer.Requests() // the texts that were synthesized
model.LastRequest()    // the last llm.PromptRequest
```

`stttest.Transcriber.Transcribe`, `ttstest.Synthesizer.AudioFor` and
`llmtest.Model.StreamFunc` let you script responses and failures per call.

## Silero VAD

`vad/silero` wraps the Silero ONNX model. It needs cgo, the ONNX runtime
(1.18.x), and the `silero` build tag. Without the tag the package still
compiles, but `NewProvider` returns an error, so the rest of the library
never needs the runtime.

```go
detector, err := silero.NewProvider(silero.DefaultConfig("/path/to/silero_vad.onnx"))
```

Build with the runtime's paths:

```sh
ORT=/path/to/onnxruntime
LIBRARY_PATH=$ORT/lib C_INCLUDE_PATH=$ORT/include \
CGO_LDFLAGS="-L$ORT/lib -Wl,-rpath,$ORT/lib" \
go build -tags silero ./...
```

A Silero detector is stateful, so create one per audio stream. The
`wsserver` handlers do this through `VADOptions.NewDetector`.

## Examples

| Example | What it shows |
| --- | --- |
| [`transcribe-file`](examples/transcribe-file/main.go) | VAD and STT: split a PCM file into turns and transcribe each one |
| [`synthesize-file`](examples/synthesize-file/main.go) | TTS only: stream text, one sentence per request, into a PCM file |
| [`respond-to-speech`](examples/respond-to-speech/main.go) | LLM and TTS: speak an OpenRouter reply phrase by phrase |
| [`route-transcript`](examples/route-transcript/main.go) | Decisions: ask Jev what to do with something the user said |
| [`voice-server`](examples/voice-server/main.go) | WebSocket `/stt`, `/tts` and `/vad` endpoints, with `-fake` for keyless testing |

```sh
DEEPGRAM_API_KEY=... go run ./examples/transcribe-file -provider deepgram speech.pcm
DEEPGRAM_API_KEY=... go run ./examples/synthesize-file -out hello.pcm "Hello there."
```

Convert audio to the expected format with
`ffmpeg -i in.mp3 -f s16le -ac 1 -ar 16000 speech.pcm`, and play PCM with
`ffplay -f s16le -ar 16000 -ch_layout mono hello.pcm`.

## Development

```sh
make test   # go vet, then go test -race ./...
make fmt    # gofmt -w .
make test-silero ORT_DIR=/path/to/onnxruntime VOXKIT_SILERO_MODEL=/path/to/silero_vad.onnx
```

Provider tests run against local fake servers, so no API keys are needed.
The real-model Silero tests are skipped unless `VOXKIT_SILERO_MODEL` is set.

## License

[MIT](LICENSE)
