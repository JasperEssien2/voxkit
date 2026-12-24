package deepgram

import msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/listen/v1/websocket/interfaces"

const (
	messageBufferSize = 16
)

type liveMessageHandler struct {
	messageCh chan *msginterfaces.MessageResponse
	closeCh   chan *msginterfaces.CloseResponse
	errorCh   chan *msginterfaces.ErrorResponse
}

func newLiveMessageHandler() *liveMessageHandler {
	return &liveMessageHandler{
		messageCh: make(chan *msginterfaces.MessageResponse, messageBufferSize),
		closeCh:   make(chan *msginterfaces.CloseResponse, 1),
		errorCh:   make(chan *msginterfaces.ErrorResponse, 1),
	}
}

func (h *liveMessageHandler) GetOpen() []*chan *msginterfaces.OpenResponse { return nil }

func (h *liveMessageHandler) GetMessage() []*chan *msginterfaces.MessageResponse {
	return []*chan *msginterfaces.MessageResponse{&h.messageCh}
}

func (h *liveMessageHandler) GetMetadata() []*chan *msginterfaces.MetadataResponse { return nil }

func (h *liveMessageHandler) GetSpeechStarted() []*chan *msginterfaces.SpeechStartedResponse {
	return nil
}

func (h *liveMessageHandler) GetUtteranceEnd() []*chan *msginterfaces.UtteranceEndResponse {
	return nil
}

func (h *liveMessageHandler) GetClose() []*chan *msginterfaces.CloseResponse {
	return []*chan *msginterfaces.CloseResponse{&h.closeCh}
}

func (h *liveMessageHandler) GetError() []*chan *msginterfaces.ErrorResponse {
	return []*chan *msginterfaces.ErrorResponse{&h.errorCh}
}

func (h *liveMessageHandler) GetUnhandled() []*chan *[]byte { return nil }
