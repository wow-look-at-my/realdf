// system.go holds devID.

package main

import (
	"context"
	"fmt"
)

// devID is the device number of a filesystem or a block device.
type devID struct{ major, minor uint32 }

func (d devID) String() string { return fmt.Sprintf("%d:%d", d.major, d.minor) }

// fsStat holds the statfs fields that the tool uses.
type fsStat struct {
	blocks, bfree, bavail, frsize uint64
	kind                          int64 // the filesystem type number
}

// system is every way the tool reads the machine. Tests replace it.
type system interface {
	// host names the operating system that runs the tool.
	host() string
	// run executes a command and returns its standard output.
	run(ctx context.Context, name string, args ...string) ([]byte, error)
	readFile(path string) ([]byte, error)
	statfs(path string) (fsStat, error)
	// statFile returns the device of the filesystem that holds path.
	statFile(path string) (dev devID, regular bool, err error)
	// loopBacking returns the device of the filesystem that holds the backing file of a loop device.
	loopBacking(path string) (devID, error)
}
