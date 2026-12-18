ORT_DIR ?= $(HOME)/onnxruntime
VOXKIT_SILERO_MODEL ?=

.PHONY: test test-silero vet fmt

test: vet
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

test-silero:
	LIBRARY_PATH="$(ORT_DIR)/lib" C_INCLUDE_PATH="$(ORT_DIR)/include" \
	CGO_LDFLAGS="-L$(ORT_DIR)/lib -Wl,-rpath,$(ORT_DIR)/lib" \
	DYLD_LIBRARY_PATH="$(ORT_DIR)/lib" LD_LIBRARY_PATH="$(ORT_DIR)/lib" \
	VOXKIT_SILERO_MODEL="$(VOXKIT_SILERO_MODEL)" go test -race -tags silero ./...
