// Package wsserver exposes voxkit capabilities to your own clients (browsers,
// mobile apps, other services) as WebSocket endpoints. Each handler is a plain
// http.Handler, so it mounts on net/http, gin (gin.WrapH), chi, echo, etc.:
//
//	sttHandler, _ := wsserver.NewSTTHandler(wsserver.STTConfig{Transcriber: transcriber})
//	ttsHandler, _ := wsserver.NewTTSHandler(wsserver.TTSConfig{Synthesizer: synthesizer})
//	vadHandler, _ := wsserver.NewVADHandler(wsserver.VADConfig{VAD: wsserver.VADOptions{NewDetector: newDetector}})
//	mux.Handle("/stt", sttHandler)
//	mux.Handle("/tts", ttsHandler)
//	mux.Handle("/vad", vadHandler)
//
// Use any subset. The STT handler can also run VAD itself (STTConfig.VAD), so
// clients just stream microphone audio and receive turn-segmented transcripts.
//
// # Protocol
//
// Binary frames carry raw PCM16 little-endian audio. Text frames carry JSON
// objects with a "type" field. Every session starts with a server "ready"
// message and ends, after a client "stop", with a server "done" message and a
// normal close. Errors are reported as {"type":"error","message":...,
// "fatal":bool,"retryable":bool}; fatal errors close the connection.
//
// STT endpoint:
//
//	client → binary audio (any chunk size; whole samples)
//	client → {"type":"finalize"}   end the current turn (manual mode; forces a turn end with VAD)
//	client → {"type":"stop"}       finish: finalize pending audio, wait for transcripts, then "done"
//	server → {"type":"ready","sessionId":..,"capability":"stt","mode":"manual"|"vad","sampleRate":..,"channels":..}
//	server → {"type":"transcribed_interim"|"transcribed_success"|"transcribed_finalized","turnId":..,"text":..,"confidence":..}
//	server → {"type":"transcribed_error","turnId":..,"message":..}
//	server → VAD messages (below) when VAD is enabled
//
// VAD endpoint (and STT with VAD enabled):
//
//	client → binary audio, {"type":"stop"}
//	server → {"type":"speech_started"|"speech_resumed","turnId":..,"audioDurationMs":..}
//	server → {"type":"pause","turnId":..,"speechDurationMs":..,"pauseDurationMs":..}
//	server → {"type":"end_turn","turnId":..,"speechDurationMs":..}
//
// TTS endpoint:
//
//	client → {"type":"speak","text":"Hello there.","id":"optional-client-id"}
//	client → {"type":"clear"}      abandon the active and queued requests (barge-in)
//	client → {"type":"stop"}       finish queued speech, then "done"
//	server → {"type":"speech_queued","id":..}
//	server → binary audio chunks for the request at the head of the queue
//	server → {"type":"speech_done","id":..,"cleared":bool}
//
// Requests are synthesized in order, so binary audio received between a
// request's first chunk and its "speech_done" belongs to that request.
package wsserver
