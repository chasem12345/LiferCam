package soundfilter

// FromPCM16 appends to dst the samples in [-1, 1) of little-endian 16-bit mono
// PCM (int16 / 32768). A trailing odd byte is dropped.
func FromPCM16(dst []float32, pcm []byte) []float32 {
	for i := 0; i+1 < len(pcm); i += 2 {
		dst = append(dst, float32(int16(uint16(pcm[i])|uint16(pcm[i+1])<<8))/32768)
	}
	return dst
}

// AppendPCM16 is the way back, holding what is too loud to full scale.
func AppendPCM16(dst []byte, samples []float32) []byte {
	for _, v := range samples {
		n := int(max(min(v*32768, 32767), -32768))
		dst = append(dst, byte(n), byte(n>>8))
	}
	return dst
}
