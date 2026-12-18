package silero

import (
	"encoding/binary"
	"testing"
)

func TestPCM16LEToFloat32(t *testing.T) {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint16(data[0:2], 0x4000)
	binary.LittleEndian.PutUint16(data[2:4], 0xC000)

	pcm, energy, err := pcm16LEToFloat32(data, 2)
	if err != nil {
		t.Fatalf("convert pcm: %v", err)
	}
	if len(pcm) != 2 {
		t.Fatalf("expected 2 samples, got %d", len(pcm))
	}
	if pcm[0] != 0.5 || pcm[1] != -0.5 {
		t.Fatalf("unexpected samples: %v", pcm)
	}
	if energy <= 0 {
		t.Fatalf("expected positive energy, got %f", energy)
	}
}
