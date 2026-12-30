package sound

// The quiet gate is a measurement option, off unless asked for, and not part
// of LiferList's rules. Normalising brings every window to the same level, so
// near-silence reaches the model at full volume, and the model has no class
// for "nothing". The gate skips such a window before the model sees it.

// quiet reports whether a window is below the gate: its peak before
// normalising is under threshold. A threshold of 0 or less is no gate.
func quiet(window []float32, threshold float64) bool {
	return threshold > 0 && float64(Peak(window)) < threshold
}
