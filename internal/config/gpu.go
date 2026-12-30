package config

// Which models run on an NVIDIA graphics card, the word "gpu" of the settings
// file. It takes effect at the next start. The card needs the GPU build of
// ONNX Runtime and NVIDIA's libraries (docs/load.md); without them the
// processor is used and the log says so.
const (
	GPUOff    = "off"    // everything on the processor
	GPUFinder = "finder" // the bird finder on the card
	GPUAll    = "all"    // the finder, the namer and the sound model on the card
)

// ValidGPU says whether word is one of the three, or left out, which is off.
func ValidGPU(word string) bool {
	return word == "" || word == GPUOff || word == GPUFinder || word == GPUAll
}
