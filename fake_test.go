package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeSystem answers from maps. A command key is the first a couple of words of the command line.
type fakeSystem struct {
	os       string
	cmds     map[string]cmdResult
	files    map[string]string
	stats    map[string]fsStat
	hang     []string
	fileDevs map[string]devID
	blockDev []string
	loops    map[string]devID
}

func (f *fakeSystem) host() string { return cmp.Or(f.os, hostLinux) }

func (f *fakeSystem) run(_ context.Context, name string, args ...string) ([]byte, error) {
	r, ok := f.cmds[strings.Join(append([]string{name}, args[:min(1, len(args))]...), " ")]
	if !ok {
		return nil, exec.ErrNotFound
	}
	if name == "fsutil" && strings.HasSuffix(args[len(args)-1], `\`) {
		return []byte("Error 3: The system cannot find the path specified.\r\n"), errors.New("exit status 1")
	}
	return []byte(r.out), r.err
}

func (f *fakeSystem) readFile(path string) ([]byte, error) {
	s, ok := f.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return []byte(s), nil
}

func (f *fakeSystem) statfs(path string) (fsStat, error) {
	if slices.Contains(f.hang, path) {
		select {}
	}
	s, ok := f.stats[path]
	if !ok {
		return fsStat{}, errors.New("permission denied")
	}
	return s, nil
}

func (f *fakeSystem) statFile(path string) (devID, bool, error) {
	if slices.Contains(f.blockDev, path) {
		return devID{}, false, nil
	}
	if d, ok := f.fileDevs[path]; ok {
		return d, true, nil
	}
	// The last mount on a mount point is the one that a process sees.
	mounts, err := parseMountinfo(f.files["/proc/self/mountinfo"])
	if err != nil {
		return devID{}, false, err
	}
	for _, m := range slices.Backward(mounts) {
		if m.point == path {
			return m.dev, false, nil
		}
	}
	return devID{}, false, os.ErrNotExist
}

func (f *fakeSystem) loopBacking(path string) (devID, error) {
	d, ok := f.loops[path]
	if !ok {
		return devID{}, os.ErrPermission
	}
	return d, nil
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return string(data)
}

// machine is the server that the fixtures come from.
// The ZFS inputs are real output. The statfs figures are made up.
func machine(t *testing.T) *fakeSystem {
	t.Helper()
	return &fakeSystem{
		cmds: map[string]cmdResult{
			"zpool list": {out: fixture(t, "zpool_list.txt")},
			"zfs list":   {out: fixture(t, "zfs_list.txt")},
			"zpool get":  {out: fixture(t, "zpool_get.txt")},
		},
		files: map[string]string{
			"/proc/self/mountinfo":      fixture(t, "mountinfo.txt"),
			"/sys/dev/block/251:0/size": "7814037101\n",
		},
		stats: map[string]fsStat{
			"/boot":        {blocks: 1000, bfree: 600, bavail: 600, frsize: 4096},
			"/mnt/disk1":   {blocks: 976492544, bfree: 244123136, bavail: 244123136, frsize: 4096},
			"/mnt/disk9":   {blocks: 976492544, bfree: 100000000, bavail: 90000000, frsize: 4096},
			"/mnt/ssdpool": {blocks: 1800000000, bfree: 283606047, bavail: 283606047, frsize: 4096},
		},
		loops: map[string]devID{"/dev/loop2": {0, 53}},
	}
}

func mustCollect(t *testing.T, sys system) report {
	t.Helper()
	rep, err := collect(sys, unitDecimal)
	require.NoError(t, err)
	return rep
}

func find(t *testing.T, rep report, name string) row {
	t.Helper()
	for _, r := range rep.rows {
		if r.name == name {
			return r
		}
	}
	require.Failf(t, "row not found", "no row named %s", name)
	return row{}
}

func notes(r row) string { return strings.Join(r.notes, "; ") }

// execute runs the command and returns what it printed.
func execute(sys system, args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	cmd := newRootCmd(sys, &out, &errOut)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}
