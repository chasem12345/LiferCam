package capture

import "io"

// drainSound passes ffmpeg's sound on as it comes, until it ends. The pipe
// must be emptied for as long as ffmpeg runs, so what the sink cannot take is
// lost and nothing here ever stops reading.
func drainSound(from io.Reader, to io.Writer) {
	buf := make([]byte, 6400) // a tenth of a second
	for {
		n, err := from.Read(buf)
		if n > 0 {
			to.Write(buf[:n]) //nolint:errcheck // the reading goes on whatever the sink says
		}
		if err != nil {
			return
		}
	}
}
