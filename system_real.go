package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

type realSystem struct{}

func (realSystem) host() string { return runtime.GOOS }

func (realSystem) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

func (realSystem) readFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (realSystem) statfs(path string) (fsStat, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return fsStat{}, err
	}
	frsize := uint64(s.Frsize)
	if frsize == 0 {
		frsize = uint64(s.Bsize)
	}
	return fsStat{blocks: s.Blocks, bfree: s.Bfree, bavail: s.Bavail, frsize: frsize, kind: int64(s.Type)}, nil
}

func (realSystem) statFile(path string) (devID, bool, error) {
	var s unix.Stat_t
	if err := unix.Stat(path, &s); err != nil {
		return devID{}, false, err
	}
	return toDevID(uint64(s.Dev)), s.Mode&unix.S_IFMT == unix.S_IFREG, nil
}

func (realSystem) loopBacking(path string) (devID, error) {
	f, err := os.Open(path)
	if err != nil {
		return devID{}, err
	}
	defer f.Close()
	info, err := unix.IoctlLoopGetStatus64(int(f.Fd()))
	if err != nil {
		return devID{}, err
	}
	return toDevID(info.Device), nil
}

func toDevID(dev uint64) devID { return devID{unix.Major(dev), unix.Minor(dev)} }
