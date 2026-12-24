package vorbis

import (
	"errors"
	"io"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

func isDamage(err error) bool { return errors.Is(err, audio.ErrDamaged) }
func isEOF(err error) bool    { return err == io.EOF }
