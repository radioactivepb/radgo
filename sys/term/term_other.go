//go:build !windows && !darwin && !(linux && (386 || amd64 || arm || arm64 || riscv64 || loong64 || s390x))

package term

import "os"

type sysState struct{}

func isTerminal(*os.File) bool                 { return false }
func getState(*os.File) (*State, error)        { return nil, ErrUnsupported }
func restore(*os.File, *State) error           { return ErrUnsupported }
func makeMode(*os.File, mode) (*State, error)  { return nil, ErrUnsupported }
func size(*os.File) (Winsize, error)           { return Winsize{}, ErrUnsupported }
func enableVT(*os.File) error                  { return ErrUnsupported }
func resizeEvents() (<-chan struct{}, func())  { return nil, func() {} }
func consoleColor(*os.File) (ColorLevel, bool) { return ColorNone, false }
