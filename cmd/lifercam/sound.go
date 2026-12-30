package main

// Writing the sound of a heard bird: the recording and its picture.

import (
	"context"
	"os"
	"path/filepath"

	"lifercam/internal/sound"
	"lifercam/internal/soundclip"
	"lifercam/internal/store"
)

// keepSound writes the sound of one saved run into the picture folder. A
// species ruled out at the feeder is on no page, so its sound is not kept: it
// would only take room from the others.
func keepSound(st *store.Store, run string) func(context.Context, string, sound.Run, []int16) error {
	return func(ctx context.Context, camera string, r sound.Run, pcm []int16) error {
		fe, err := st.Feeder()
		if err != nil || fe[r.ID].Answer == store.AnswerNever {
			return err
		}
		dir, err := os.MkdirTemp("", "lifercam-sound")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		recording, picture := filepath.Join(dir, "sound.m4a"), filepath.Join(dir, "sound.png")
		if err := soundclip.Encode(ctx, "ffmpeg", pcm, recording); err != nil {
			return err
		}
		f, err := os.Create(picture)
		if err != nil {
			return err
		}
		err = soundclip.WritePicture(f, pcm)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		return st.SaveSound(run, camera, r.ID, r.Start, recording, picture)
	}
}
