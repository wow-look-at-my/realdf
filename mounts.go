// mounts.go holds parseMountinfo.

package main

import (
	"fmt"

	"github.com/wow-look-at-my/go-containers/set"
	"regexp"
	"strconv"
	"strings"
)

type mount struct {
	dev    devID
	root   string
	point  string
	fstype string
	source string
}

// parseMountinfo reads /proc/self/mountinfo.
func parseMountinfo(data string) ([]mount, error) {
	var mounts []mount
	for _, raw := range strings.Split(data, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		head, tail, ok := strings.Cut(raw, " - ")
		h, t := strings.Fields(head), strings.Fields(tail)
		if !ok || len(h) < 5 || len(t) < 2 {
			return nil, fmt.Errorf("mountinfo: cannot read line %q", raw)
		}
		maj, mnr, ok := strings.Cut(h[2], ":")
		a, errA := strconv.ParseUint(maj, 10, 32)
		b, errB := strconv.ParseUint(mnr, 10, 32)
		if !ok || errA != nil || errB != nil {
			return nil, fmt.Errorf("mountinfo: bad device number %q", h[2])
		}
		mounts = append(mounts, mount{
			dev:    devID{uint32(a), uint32(b)},
			root:   unescape(h[3]),
			point:  unescape(h[4]),
			fstype: t[0],
			source: unescape(t[1]),
		})
	}
	return mounts, nil
}

var octalEscape = regexp.MustCompile(`\\[0-7]{3}`)

// unescape decodes the octal escapes that the kernel writes for spaces and tabs.
func unescape(s string) string {
	return octalEscape.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseUint(m[1:], 8, 8)
		return string(rune(n))
	})
}

// Filesystems where statfs comes from a server.
var remoteFS = set.Of(
	"nfs", "nfs4", "cifs", "smb3", "smbfs", "9p",
	"ceph", "lustre", "afs", "fuse.sshfs", "fuse.glusterfs",
)

// Filesystems where statfs free space is the filesystem's own estimate.
var estimateFS = set.Of("btrfs", "bcachefs")

// Read-only images. They are not storage that can take data.
var imageFS = set.Of("squashfs", "iso9660", "erofs", "udf", "cramfs", "romfs")

// listed reports whether a mount is real storage that gets its own row.
// Union views, overlays and RAM filesystems have no /dev source, so they fall out here.
func (m mount) listed() bool {
	if m.fstype == "zfs" || imageFS.Contains(m.fstype) {
		return false
	}
	return remoteFS.Contains(m.fstype) || strings.HasPrefix(m.source, "/dev/")
}

// better reports whether m is a better mount than old to show for one filesystem.
func (m mount) better(old mount) bool {
	if (m.root == "/") != (old.root == "/") {
		return m.root == "/"
	}
	return len(m.point) < len(old.point)
}

var loopPath = regexp.MustCompile(`^(/dev/loop\d+)(p\d+)?$`)

// naturalLess sorts disk2 before disk10.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		na, nb := digits(a), digits(b)
		if na > 0 && nb > 0 {
			x, _ := strconv.ParseUint(a[:na], 10, 64)
			y, _ := strconv.ParseUint(b[:nb], 10, 64)
			if x != y {
				return x < y
			}
			a, b = a[na:], b[nb:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && n < 18 && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}
