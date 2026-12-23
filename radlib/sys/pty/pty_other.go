//go:build !linux && !darwin && !(windows && go1.25)

package pty

import (
	"os"
	"os/exec"
)

func open() (ptm, tty *os.File, err error)       { return nil, nil, ErrUnsupported }
func start(*exec.Cmd, Options) (*os.File, error) { return nil, ErrUnsupported }
func setSize(*os.File, Winsize) error            { return ErrUnsupported }
func size(*os.File) (Winsize, error)             { return Winsize{}, ErrUnsupported }
func foregroundPgrp(*os.File) (int, error)       { return 0, ErrUnsupported }
func canonical(*os.File) (bool, error)           { return false, ErrUnsupported }
