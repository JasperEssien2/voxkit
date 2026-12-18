# Changelog

## v0.1.0

First release.

- STT (`stt`): streaming `Transcriber` and one-shot `Recognizer` for Deepgram and ElevenLabs.
- TTS (`tts`): one-shot `Synthesizer` and streaming `StreamSynthesizer` for Deepgram and ElevenLabs.
- LLM (`llm`, `llm/openrouter`, `llm/respond`): provider-neutral model interface, OpenRouter provider, streaming reply to speakable phrases.
- VAD (`vad`, `vad/energy`, `vad/silero`): turn detection with an energy detector and an optional Silero build (`-tags silero`).
- `wsserver`: `http.Handler`s that serve STT, TTS and VAD over WebSockets.
- `stttest`, `ttstest`, `llmtest`: in-memory fakes.
- Logging: a nil logger writes to stderr at Info level. Set `VOXKIT_LOG_LEVEL=debug|info|error|off`, pass your own `logging.Logger`, or use `logging.Nop()`.
