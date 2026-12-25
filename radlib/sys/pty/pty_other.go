//go:build !linux && !darwin && !(windows && go1.25)

package pty

import (
	"os"
	"os/exec"
)

// sysPty is what a Pty holds on this system: nothing, as there is none.
type sysPty struct{}

func open() (ptm, tty *os.File, err error)   { return nil, nil, ErrUnsupported }
func start(*exec.Cmd, Options) (*Pty, error) { return nil, ErrUnsupported }

func isEnd(error) bool { return false }

func (p *Pty) file() *os.File                     { return nil }
func (p *Pty) release()                           {}
func (p *Pty) readKept([]byte) (int, bool, error) { return 0, false, nil }
func (p *Pty) setSize(Winsize) error              { return ErrUnsupported }
func (p *Pty) size() (Winsize, error)             { return Winsize{}, ErrUnsupported }
func (p *Pty) foregroundPgrp() (int, error)       { return 0, ErrUnsupported }
func (p *Pty) canonical() (bool, error)           { return false, ErrUnsupported }
