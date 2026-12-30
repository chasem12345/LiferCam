package config

// How much the program writes in its log, the owner's choice on the Settings
// page. It takes effect at once (the program holds a slog.LevelVar).

import "log/slog"

// The words of logLevel: the usual amount, everything (for finding a fault) and
// only problems.
const (
	LogInfo  = "info"
	LogDebug = "debug"
	LogWarn  = "warn"
)

// SlogLevel is the level a logLevel word stands for; any other word, and none,
// is the usual amount.
func SlogLevel(word string) slog.Level {
	switch word {
	case LogDebug:
		return slog.LevelDebug
	case LogWarn:
		return slog.LevelWarn
	}
	return slog.LevelInfo
}

// ValidLogLevel says whether word is one of the three.
func ValidLogLevel(word string) bool {
	return word == LogInfo || word == LogDebug || word == LogWarn
}
