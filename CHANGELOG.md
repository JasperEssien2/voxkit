# Changelog

## Unreleased

- Decisions: `decision.Model` asks decision models such as Jev typed questions (`Noul`, `Choice`, `Score`, `Box`), with an OpenRouter provider in `decision/openrouter` and a `decisiontest` fake.
- LLM: `llm.PromptRequest.Attachments` sends images and documents with a prompt.
- LLM: a reply cut off at the completion token limit now fails with `llm.ErrTruncated` instead of being returned as if it were complete.
- LLM: `llm.PromptRequest.WebSearch` lets the model search the web while answering. `llm/openrouter`'s `Config.WebSearchEngine` picks the search engine.
- LLM: `llm.FileModel` generates files by running code in a provider sandbox, with an OpenRouter implementation in `llm/openrouter` that uses its beta shell tool.
- TTS: one-shot `Synthesize` can return MP3: set `Encoding: "mp3"` for Deepgram (with an optional `BitRate`), or an `mp3_…` `OutputFormat` for ElevenLabs. Streaming still needs PCM.
- TTS: `tts.VoiceLister` lists the available voices, with filtering, for Deepgram and ElevenLabs. `ttsclient.Client` gains `ListVoices`, and the `ttstest` fake a `Voices` field.

## v0.1.0

First release.

- STT (`stt`): streaming `Transcriber` and one-shot `Recognizer` for Deepgram and ElevenLabs.
- TTS (`tts`): one-shot `Synthesizer` and streaming `StreamSynthesizer` for Deepgram and ElevenLabs.
- LLM (`llm`, `llm/openrouter`, `llm/respond`): provider-neutral model interface, OpenRouter provider, streaming reply to speakable phrases.
- VAD (`vad`, `vad/energy`, `vad/silero`): turn detection with an energy detector and an optional Silero build (`-tags silero`).
- `wsserver`: `http.Handler`s that serve STT, TTS and VAD over WebSockets.
- `stttest`, `ttstest`, `llmtest`: in-memory fakes.
- Logging: a nil logger writes to stderr at Info level. Set `VOXKIT_LOG_LEVEL=debug|info|error|off`, pass your own `logging.Logger`, or use `logging.Nop()`.
