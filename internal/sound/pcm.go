package sound

// FromPCM16 turns little-endian 16-bit mono PCM into samples in [-1, 1)
// (int16 / 32768), appending to dst. A trailing odd byte is dropped.
func FromPCM16(dst []float32, pcm []byte) []float32 {
	for i := 0; i+1 < len(pcm); i += 2 {
		dst = append(dst, float32(int16(uint16(pcm[i])|uint16(pcm[i+1])<<8))/32768)
	}
	return dst
}
