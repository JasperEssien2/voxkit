// Package silero implements vad.Detector with the Silero VAD ONNX model.
//
// The real implementation needs CGO and ONNX Runtime and is compiled only with
// the "silero" build tag:
//
//	CGO_LDFLAGS="-L/path/to/onnxruntime/lib" go build -tags silero ./...
//
// Without the tag NewProvider returns an error, so packages that merely import
// silero still build anywhere. Silero keeps recurrent state between windows:
// create one Provider per audio stream and feed it fixed-size frames (512
// samples at 16 kHz, 256 at 8 kHz); audio.Framer produces such frames.
package silero

import "github.com/JasperEssien2/voxkit/vad"

var _ vad.Detector = (*Provider)(nil)
