//go:build !windows && !darwin && !(linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package serial

import "time"

type sysPort struct{}

func (s *sysPort) open(string, Options) error              { return ErrUnsupported }
func (s *sysPort) configure(Options, bool) error           { return ErrUnsupported }
func (s *sysPort) read([]byte, time.Duration) (int, error) { return 0, ErrUnsupported }
func (s *sysPort) write([]byte) (int, error)               { return 0, ErrUnsupported }
func (s *sysPort) drain() error                            { return ErrUnsupported }
func (s *sysPort) flush(bool, bool) error                  { return ErrUnsupported }
func (s *sysPort) setLine(line, bool) error                { return ErrUnsupported }
func (s *sysPort) status() (ModemStatus, error)            { return ModemStatus{}, ErrUnsupported }
func (s *sysPort) setBreak(bool) error                     { return ErrUnsupported }
func (s *sysPort) close() error                            { return ErrUnsupported }
func (s *sysPort) lost(err error) error                    { return err }
