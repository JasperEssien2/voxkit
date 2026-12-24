package deepgram

import msginterfaces "github.com/deepgram/deepgram-go-sdk/v3/pkg/api/speak/v1/websocket/interfaces"

const (
	binaryBufferSize = 32
	closeBufferSize  = 2
)

type liveMessageHandler struct {
	binaryCh chan *[]byte
	flushCh  chan *msginterfaces.FlushedResponse
	clearCh  chan *msginterfaces.ClearedResponse
	closeCh  chan *msginterfaces.CloseResponse
	errorCh  chan *msginterfaces.ErrorResponse
}

func newLiveMessageHandler() *liveMessageHandler {
	return &liveMessageHandler{
		binaryCh: make(chan *[]byte, binaryBufferSize),
		flushCh:  make(chan *msginterfaces.FlushedResponse, 1),
		clearCh:  make(chan *msginterfaces.ClearedResponse, 1),
		// The SDK can route one close from its reader and another from Stop.
		// Buffer both so the reader cannot leak after our consumer has returned.
		closeCh: make(chan *msginterfaces.CloseResponse, closeBufferSize),
		errorCh: make(chan *msginterfaces.ErrorResponse, 1),
	}
}

func (h *liveMessageHandler) GetBinary() []*chan *[]byte {
	return []*chan *[]byte{&h.binaryCh}
}

func (h *liveMessageHandler) GetOpen() []*chan *msginterfaces.OpenResponse { return nil }

func (h *liveMessageHandler) GetMetadata() []*chan *msginterfaces.MetadataResponse { return nil }

func (h *liveMessageHandler) GetFlush() []*chan *msginterfaces.FlushedResponse {
	return []*chan *msginterfaces.FlushedResponse{&h.flushCh}
}

func (h *liveMessageHandler) GetClear() []*chan *msginterfaces.ClearedResponse {
	return []*chan *msginterfaces.ClearedResponse{&h.clearCh}
}

func (h *liveMessageHandler) GetClose() []*chan *msginterfaces.CloseResponse {
	return []*chan *msginterfaces.CloseResponse{&h.closeCh}
}

func (h *liveMessageHandler) GetWarning() []*chan *msginterfaces.WarningResponse { return nil }

func (h *liveMessageHandler) GetError() []*chan *msginterfaces.ErrorResponse {
	return []*chan *msginterfaces.ErrorResponse{&h.errorCh}
}

func (h *liveMessageHandler) GetUnhandled() []*chan *[]byte { return nil }
