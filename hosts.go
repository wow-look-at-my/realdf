// hosts.go holds hostLinux.

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// One binary runs on every host, so the host is a run-time value and never a build tag.
const (
	hostLinux   = "linux"
	hostDarwin  = "darwin"
	hostWindows = "windows"
)

// readMounts lists the mounted filesystems of the host.
// The second result holds failures that make the list incomplete.
func readMounts(ctx context.Context, sys system) ([]mount, []string, error) {
	switch sys.host() {
	case hostDarwin:
		return darwinMounts(ctx, sys)
	case hostWindows:
		return windowsMounts(ctx, sys)
	case hostLinux:
		data, err := sys.readFile("/proc/self/mountinfo")
		if err != nil {
			return nil, nil, fmt.Errorf("cannot read the mount table: %w", err)
		}
		mounts, err := parseMountinfo(string(data))
		return mounts, nil, err
	}
	return nil, nil, fmt.Errorf("realdf does not know how to list the volumes of %s", sys.host())
}

// runAll runs commands at the same time.
func runAll(ctx context.Context, sys system, commands ...[]string) []cmdResult {
	results := make([]cmdResult, len(commands))
	var wg sync.WaitGroup
	for i, c := range commands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := sys.run(ctx, c[0], c[1:]...)
			results[i] = cmdResult{string(out), err}
		}()
	}
	wg.Wait()
	return results
}

// numberDevices gives each filesystem a device number of its own.
// macOS and Windows print none, and the nesting code needs one to name a host.
func numberDevices(mounts []mount) {
	ids := map[string]uint32{}
	for i := range mounts {
		key := mounts[i].key()
		if ids[key] == 0 {
			ids[key] = uint32(len(ids) + 1)
		}
		mounts[i].dev = devID{0, ids[key]}
	}
}

// darwinMounts reads the mounts and the attached disk images of a macOS host.
func darwinMounts(ctx context.Context, sys system) ([]mount, []string, error) {
	res := runAll(ctx, sys, []string{"/sbin/mount"}, []string{"/usr/bin/hdiutil", "info"})
	if res[0].err != nil {
		return nil, nil, fmt.Errorf("cannot list the mounts: %s", describe(res[0].err))
	}
	mounts := parseDarwinMount(res[0].out)
	if len(mounts) == 0 {
		return nil, nil, errors.New("cannot read the output of mount")
	}
	numberDevices(mounts)
	var problems []string
	if res[1].err != nil {
		problems = append(problems, "hdiutil failed, so a disk image can count twice in the total: "+describe(res[1].err))
	}
	images := parseHdiutilInfo(res[1].out)
	for i := range mounts {
		m := &mounts[i]
		file, ok := images[wholeDisk(m.source)]
		if !ok {
			continue
		}
		m.image = file
		if h := holder(mounts, file); h != nil {
			m.imageHost = &h.dev
		}
	}
	return mounts, problems, nil
}

// darwinMount matches "/dev/disk3s5 on /System/Volumes/Data (apfs, local, journaled)".
var darwinMount = regexp.MustCompile(`^(.+?) on (/.*) \(([^()]+)\)$`)

func parseDarwinMount(out string) []mount {
	var mounts []mount
	at := map[string]int{}
	for _, raw := range strings.Split(out, "\n") {
		f := darwinMount.FindStringSubmatch(strings.TrimRight(raw, "\r"))
		if f == nil {
			continue
		}
		opts := strings.Split(f[3], ", ")
		m := mount{source: f[1], point: f[2], fstype: opts[0]}
		for _, o := range opts[1:] {
			m.readonly = m.readonly || o == "read-only"
		}
		// The volumes of one APFS container share all of its space, so the container is the storage.
		if d := wholeDisk(m.source); m.fstype == "apfs" && d != "" {
			m.group, m.shared = "/dev/"+d, true
		}
		// A later mount on the same point covers the earlier one.
		if i, ok := at[m.point]; ok {
			mounts[i].covered = true
		}
		at[m.point] = len(mounts)
		mounts = append(mounts, m)
	}
	return mounts
}

var diskName = regexp.MustCompile(`^/dev/(disk\d+)(s\d+)*$`)

// wholeDisk answers "disk3" for /dev/disk3s1s1, or "" for a source that is not a disk.
func wholeDisk(source string) string {
	if f := diskName.FindStringSubmatch(source); f != nil {
		return f[1]
	}
	return ""
}

// parseHdiutilInfo maps each disk of an attached image to the image file.
func parseHdiutilInfo(out string) map[string]string {
	images := map[string]string{}
	file := ""
	for _, raw := range strings.Split(out, "\n") {
		if strings.HasPrefix(raw, "====") {
			file = ""
			continue
		}
		if key, value, ok := strings.Cut(raw, ":"); ok && strings.TrimSpace(key) == "image-path" {
			file = strings.TrimSpace(value)
			continue
		}
		f := strings.Fields(raw)
		if file == "" || len(f) == 0 {
			continue
		}
		if d := wholeDisk(f[0]); d != "" {
			images[d] = file
		}
	}
	return images
}

// holder answers the mount that holds a file: the one with the longest mount point above it.
func holder(mounts []mount, file string) *mount {
	var best *mount
	for i := range mounts {
		m := &mounts[i]
		if m.covered || (m.point != "/" && !strings.HasPrefix(file, m.point+"/")) {
			continue
		}
		if best == nil || len(m.point) > len(best.point) {
			best = m
		}
	}
	return best
}

const diskEnumKey = `HKLM\SYSTEM\CurrentControlSet\Services\disk\Enum`

// windowsMounts reads the volumes, the network drives and the disk types of a Windows host.
func windowsMounts(ctx context.Context, sys system) ([]mount, []string, error) {
	res := runAll(ctx, sys, []string{"mountvol"}, []string{"net", "use"}, []string{"reg", "query", diskEnumKey})
	// mountvol prints its list after the usage text, and some versions then exit with an error.
	mounts := parseMountvol(res[0].out)
	if len(mounts) == 0 {
		if res[0].err != nil {
			return nil, nil, fmt.Errorf("cannot list the volumes: %s", describe(res[0].err))
		}
		return nil, nil, errors.New("cannot read the output of mountvol")
	}
	var problems []string
	if res[1].err != nil && !errors.Is(res[1].err, exec.ErrNotFound) {
		problems = append(problems, "net use failed, so network drives are missing from this report: "+describe(res[1].err))
	}
	mounts = append(mounts, parseNetUse(res[1].out)...)
	doubt := diskDoubt(res[2].out)
	if res[2].err != nil {
		doubt = "Windows did not say what disks it has, so this volume can be on a virtual disk"
	}
	for i := range mounts {
		if !remoteFS.Contains(mounts[i].fstype) {
			mounts[i].doubt = doubt
		}
	}
	numberDevices(mounts)
	return mounts, problems, nil
}

var drivePath = regexp.MustCompile(`^[A-Za-z]:\\`)

// parseMountvol reads the volume list. Its text is translated, but a volume name and a drive path are not.
func parseMountvol(out string) []mount {
	var mounts []mount
	volume := ""
	for _, raw := range strings.Split(out, "\n") {
		s := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(s, `\\?\Volume{`):
			volume = s
		case volume != "" && drivePath.MatchString(s):
			mounts = append(mounts, mount{group: volume, source: strings.TrimSuffix(s, `\`), point: s, fstype: "volume"})
		}
	}
	return mounts
}

var netDrive = regexp.MustCompile(`(?m)\s([A-Za-z]:)\s+(\\\\.+?)(?:\s{2,}|\s*$)`)

func parseNetUse(out string) []mount {
	var mounts []mount
	for _, f := range netDrive.FindAllStringSubmatch(out, -1) {
		mounts = append(mounts, mount{source: f[2], point: f[1] + `\`, fstype: "smb"})
	}
	return mounts
}

var enumEntry = regexp.MustCompile(`(?m)^\s+\d+\s+REG_SZ\s+(.+?)\s*$`)

// diskDoubt says why the volumes of this machine may not be physical, or "".
// Windows gives no cheap way to tie a volume to its disk, so a doubt covers every local volume.
func diskDoubt(out string) string {
	virtual, other := 0, 0
	for _, f := range enumEntry.FindAllStringSubmatch(out, -1) {
		id := strings.ToLower(f[1])
		switch {
		case strings.HasPrefix(id, `storage\disk`) || strings.Contains(id, "storage_space"):
			return "Windows has a Storage Space, which can promise more than its disks hold"
		case strings.Contains(id, "msft") && strings.Contains(id, "virtual_disk"):
			virtual++
		default:
			other++
		}
	}
	// In a virtual machine every disk is virtual, and none of them is inside another.
	if virtual > 0 && other > 0 {
		return "a virtual disk is attached, and this volume can be the one inside it"
	}
	return ""
}

// fsutilType matches the filesystem name in the output of fsutil. The words around it are translated.
var fsutilType = regexp.MustCompile(`(?m):\s*(NTFS|ReFS|exFAT|FAT32|FAT)\s*$`)

// windowsType names the filesystem of a volume, or "" when it is not one that the tool knows.
// statfs gives a zero type number where the runtime cannot read the name, and fsutil can.
// The second result says why there is no name.
func windowsType(sys system, point string, kind int64, wait time.Duration) (string, string) {
	if name := windowsFS[kind]; name != "" {
		return name, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	// fsutil adds the last backslash itself, and rejects a path that has one.
	out, err := sys.run(ctx, "fsutil", "fsinfo", "volumeinfo", strings.TrimSuffix(point, `\`))
	if err != nil {
		// fsutil prints its errors on standard output.
		return "", "fsutil did not give the filesystem type: " + strings.Join(strings.Fields(describe(err)+" "+string(out)), " ")
	}
	// The volume label comes first and can look like a type, so the last match counts.
	found := fsutilType.FindAllStringSubmatch(string(out), -1)
	if len(found) == 0 {
		return "", "the filesystem type is not one the tool knows"
	}
	return strings.ToLower(found[len(found)-1][1]), ""
}

// windowsFS names a filesystem from the type number that statfs gives on Windows.
var windowsFS = map[int64]string{
	0x5346544e: "ntfs",
	0x72654653: "refs",
	0x2011bab0: "exfat",
	0x00004d44: "fat",
}
