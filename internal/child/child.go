// Package child ties the programs LiferCam starts (ffmpeg above all) to
// LiferCam itself, so that they end when it ends, however it ends.
//
// A clean stop already ends them through their contexts. But a program that is
// killed outright (kill -9, the out-of-memory killer, a crash in a library)
// runs no Go code on the way out, and its ffmpeg would go on: holding a
// connection to the camera, and for the large stream writing about a gigabyte
// an hour into the ring folder that nobody clears any more. Measured with the
// recovery test: after a kill -9, one of the two ffmpeg went on running.
//
// Inside Docker this cannot happen (the container's processes end together);
// it matters for a program run straight on a machine.
package child

import "os/exec"

// Tie makes cmd's process end when this program ends. Call it before
// cmd.Start. Where the system has no way to do this (only Linux and FreeBSD
// have one), it does nothing.
func Tie(cmd *exec.Cmd) { tie(cmd) }
