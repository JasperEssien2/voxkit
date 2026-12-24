package ttsclient

const (
	elevenV3ModelPrefix = "eleven_v3"

	websocketEventBufferSize = 32
	websocketErrorBufferSize = 1

	apiKeyHeader = "xi-api-key"
	closeReason  = "User ended session"

	conversationalModelID = "eleven_v3_conversational"
	wavFormatPrefix       = "wav_"

	queryModelID                = "model_id"
	queryLanguageCode           = "language_code"
	querySyncAlignment          = "sync_alignment"
	queryApplyTextNormalization = "apply_text_normalization"
	queryEnableLogging          = "enable_logging"
	querySeed                   = "seed"
	queryAutoMode               = "auto_mode"
	queryEnableSSMLParsing      = "enable_ssml_parsing"
	queryInactivityTimeout      = "inactivity_timeout"

	fieldError             = "error"
	fieldAudio             = "audio"
	fieldFinalAudioForTurn = "is_final_audio_for_turn"
	fieldIsFinal           = "is_final"
	fieldIsFinalCamel      = "isFinal"

	invalidVoiceIDChars = "/\\?#"
	minSpeed            = 0.7
	maxSpeed            = 1.2

	websocketConnectionName = "elevenlabs websocket"
)
