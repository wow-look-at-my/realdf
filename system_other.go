//go:build !linux

package main

import (
	"context"
	"errors"
)

var errLinuxOnly = errors.New("realdf reads Linux interfaces and does not work on this system")

type realSystem struct{}

func (realSystem) run(context.Context, string, ...string) ([]byte, error) { return nil, errLinuxOnly }
func (realSystem) readFile(string) ([]byte, error)                        { return nil, errLinuxOnly }
func (realSystem) statfs(string) (fsStat, error)                          { return fsStat{}, errLinuxOnly }
func (realSystem) statFile(string) (devID, bool, error)                   { return devID{}, false, errLinuxOnly }
func (realSystem) loopBacking(string) (devID, error)                      { return devID{}, errLinuxOnly }
