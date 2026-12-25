//go:build !linux && !darwin

package service

func inheritSockets() ([]Socket, error) { return nil, nil }
