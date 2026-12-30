package config

// The words of soundModel.
const (
	SoundPerch    = "perch"
	SoundBirdnet3 = "birdnet3"
)

// ValidSoundModel says whether word is one of the two.
func ValidSoundModel(word string) bool { return word == SoundPerch || word == SoundBirdnet3 }
