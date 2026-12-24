package audio

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	wavHeaderBytes    = 44
	riffChunkID       = "RIFF"
	waveFormatChunkID = "WAVEfmt "
	dataChunkID       = "data"
	fmtChunkBytes     = 16
	wavFormatPCM      = 1
	bitsPerByte       = 8
)

// PCM16ToWAV wraps raw little-endian PCM16 in a canonical 44-byte WAV (RIFF)
// header. Headerless PCM carries no format information, so batch speech APIs
// that sniff the container need this to know the sample rate and channels.
func PCM16ToWAV(pcm []byte, sampleRate, channels int) ([]byte, error) {
	if sampleRate <= 0 {
		return nil, fmt.Errorf("wav sample rate must be positive")
	}
	if channels <= 0 {
		return nil, fmt.Errorf("wav channels must be positive")
	}
	if len(pcm)%(channels*PCM16BytesPerSample) != 0 {
		return nil, fmt.Errorf("pcm data must contain whole %d-channel 16-bit samples", channels)
	}
	if uint64(len(pcm))+wavHeaderBytes-8 > math.MaxUint32 {
		return nil, fmt.Errorf("pcm data is too large for a wav container")
	}
	blockAlign := channels * PCM16BytesPerSample
	wav := make([]byte, wavHeaderBytes, wavHeaderBytes+len(pcm))
	copy(wav[0:], riffChunkID)
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(pcm)+wavHeaderBytes-8))
	copy(wav[8:], waveFormatChunkID)
	binary.LittleEndian.PutUint32(wav[16:], fmtChunkBytes)
	binary.LittleEndian.PutUint16(wav[20:], wavFormatPCM)
	binary.LittleEndian.PutUint16(wav[22:], uint16(channels))
	binary.LittleEndian.PutUint32(wav[24:], uint32(sampleRate))
	binary.LittleEndian.PutUint32(wav[28:], uint32(sampleRate*blockAlign))
	binary.LittleEndian.PutUint16(wav[32:], uint16(blockAlign))
	binary.LittleEndian.PutUint16(wav[34:], PCM16BytesPerSample*bitsPerByte)
	copy(wav[36:], dataChunkID)
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	return append(wav, pcm...), nil
}
