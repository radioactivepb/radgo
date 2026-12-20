//go:build !linux

package service

func inheritSockets() ([]Socket, error) { return nil, nil }
