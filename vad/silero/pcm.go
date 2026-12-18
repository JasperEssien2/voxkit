package silero

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	// PCM16 stores each audio sample as two bytes.
	pcm16BytesPerSample = 2
	// Signed PCM16 ranges from -32768 to 32767; divide by 32768 to normalize to about [-1, 1].
	pcm16MaxAmplitude = 32768.0
)

func pcm16LEToFloat32(data []byte, expectedSamples int) ([]float32, float64, error) {
	if len(data) == 0 {
		return nil, 0, fmt.Errorf("audio frame data is empty")
	}
	if len(data)%pcm16BytesPerSample != 0 {
		return nil, 0, fmt.Errorf("pcm16 audio data must contain an even number of bytes")
	}
	samples := len(data) / pcm16BytesPerSample
	if expectedSamples > 0 && samples != expectedSamples {
		return nil, 0, fmt.Errorf("expected %d PCM samples, got %d", expectedSamples, samples)
	}

	pcm := make([]float32, samples)
	var sumSquares float64
	for i := 0; i < samples; i++ {
		// Silero expects float samples, but browsers/backends commonly move PCM16 as bytes.
		sampleStart := i * pcm16BytesPerSample
		sampleEnd := sampleStart + pcm16BytesPerSample
		value := int16(binary.LittleEndian.Uint16(data[sampleStart:sampleEnd]))
		normalized := float32(value) / pcm16MaxAmplitude
		pcm[i] = normalized
		sumSquares += float64(normalized * normalized)
	}
	return pcm, math.Sqrt(sumSquares / float64(samples)), nil
}
