package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gb = 1000 * 1000 * 1000

// gbStat makes the statfs answer of a filesystem with blocks.
func gbStat(size, bfree, bavail uint64) fsStat {
	return fsStat{blocks: size * gb / 1000, bfree: bfree * gb / 1000, bavail: bavail * gb / 1000, frsize: 1000}
}

// mac is a macOS machine. Every volume of disk3 shares one container, and statfs says so on each.
func mac() *fakeSystem {
	return &fakeSystem{
		os: hostDarwin,
		cmds: map[string]cmdResult{
			"/sbin/mount": {out: strings.Join([]string{
				"/dev/disk3s1s1 on / (apfs, sealed, local, read-only, journaled)",
				"devfs on /dev (devfs, local, nobrowse)",
				"/dev/disk3s6 on /System/Volumes/VM (apfs, local, noexec, journaled, noatime, nobrowse)",
				"/dev/disk3s5 on /System/Volumes/Data (apfs, local, journaled, nobrowse, protect, root data)",
				"map auto_home on /System/Volumes/Data/home (autofs, automounted, nobrowse)",
				"/dev/disk6s2 on /Volumes/USB (old) (hfs, local, nodev, nosuid, journaled, noowners)",
				"/dev/disk5s1 on /Volumes/Work (apfs, local, nodev, nosuid, journaled, noowners, mounted by me)",
				"/dev/disk7s1 on /Volumes/Installer (hfs, local, nodev, nosuid, read-only, noowners, quarantine, mounted by me)",
				"/dev/disk8s1 on /Volumes/NT (ntfs, local, noowners, read-only)",
				"//me@nas/media on /Volumes/media (smbfs, nodev, nosuid, mounted by me)",
			}, "\n") + "\n"},
			"/usr/bin/hdiutil info": {out: strings.Join([]string{
				"framework       : 671",
				"driver          : 671",
				"================================================",
				"image-path      : /Users/me/work.sparseimage",
				"image-alias     : /Users/me/work.sparseimage",
				"writeable       : TRUE",
				"/dev/disk4\tGUID_partition_scheme\t",
				"/dev/disk4s1\tApple_APFS\t",
				"/dev/disk5\tEF57347C-0000-11AA-AA11-00306543ECAC\t",
				"/dev/disk5s1\t41504653-0000-11AA-AA11-00306543ECAC\t/Volumes/Work",
				"================================================",
				"image-path      : /Volumes/USB (old)/Installer.dmg",
				"/dev/disk7\tGUID_partition_scheme\t",
				"/dev/disk7s1\tApple_HFS\t/Volumes/Installer",
			}, "\n") + "\n"},
		},
		stats: map[string]fsStat{
			// bfree of the sealed system volume leaves out what the Data volume holds.
			"/":                  gbStat(500, 488, 120),
			"/Volumes/USB (old)": gbStat(64, 14, 14),
			"/Volumes/Work":      gbStat(900, 890, 880),
			"/Volumes/NT":        gbStat(250, 50, 50),
			"/Volumes/media":     gbStat(8000, 3000, 3000),
		},
	}
}

func names(rep report) []string {
	var out []string
	for _, r := range rep.rows {
		out = append(out, strings.Repeat(" ", r.depth)+r.name)
	}
	return out
}

func TestMacOS(t *testing.T) {
	rep := mustCollect(t, mac())
	assert.Empty(t, rep.problems)
	assert.Equal(t, []string{"disk3", " disk5", "disk8s1", "disk6s2", "//me@nas/media"},
		names(rep),
		"the container is one row, the installer image is none")

	disk := find(t, rep, "disk3")
	assert.Equal(t, []string{"500 GB", "380 GB", "120 GB", "76%"}, figures(disk), "used covers every volume of the container")
	assert.Equal(t, trustExact, disk.trust, notes(disk))
	assert.Empty(t, disk.notes, "the container takes writes although / is read-only")
	assert.Equal(t, "/", disk.mount)

	work := find(t, rep, "disk5")
	assert.Equal(t, "disk3", work.host, "the image file is under /Users, which is on the container")
	assert.Equal(t, uint64(120*gb), work.free, "the image cannot hold more than its host")
	assert.Equal(t, trustExact, work.trust, notes(work))

	nt := find(t, rep, "disk8s1")
	assert.Zero(t, nt.free)
	assert.Equal(t, uint64(200*gb), nt.capacity())
	assert.Contains(t, notes(nt), "read-only, so nothing can be written")

	share := find(t, rep, "//me@nas/media")
	assert.Equal(t, trustUnverified, share.trust)
	assert.Equal(t, "remote filesystem: the server reports these figures", notes(share))
}

func TestMacOSFailures(t *testing.T) {
	t.Run("a later mount covers an earlier one", func(t *testing.T) {
		sys := mac()
		sys.cmds["/sbin/mount"] = cmdResult{out: "/dev/disk3s1 on / (apfs, local)\n/dev/disk8s1 on /Volumes/X (hfs, local)\n/dev/disk9s1 on /Volumes/X (hfs, local)\n"}
		sys.stats["/Volumes/X"] = gbStat(10, 5, 5)
		rep := mustCollect(t, sys)
		assert.True(t, find(t, rep, "disk8s1").unknown)
		assert.Equal(t, trustExact, find(t, rep, "disk9s1").trust)
	})
	t.Run("hdiutil fails", func(t *testing.T) {
		sys := mac()
		sys.cmds["/usr/bin/hdiutil info"] = cmdResult{err: errors.New("boom")}
		_, stderr, err := execute(sys)
		require.ErrorIs(t, err, errIncomplete)
		assert.Contains(t, stderr, "a disk image can count twice in the total")
	})
	t.Run("mount fails", func(t *testing.T) {
		sys := mac()
		sys.cmds["/sbin/mount"] = cmdResult{err: errors.New("boom")}
		_, _, err := execute(sys)
		assert.ErrorContains(t, err, "cannot list the mounts: boom")
		sys.cmds["/sbin/mount"] = cmdResult{out: "?\n"}
		_, _, err = execute(sys)
		assert.ErrorContains(t, err, "cannot read the output of mount")
	})
}

const mountvolUsage = "Creates, deletes, or lists a volume mount point.\r\n\r\nMOUNTVOL [drive:]path VolumeName\r\n\r\nPossible values for VolumeName along with current mount points are:\r\n\r\n"

func enum(ids ...string) string {
	out := "\r\nHKEY_LOCAL_MACHINE\\SYSTEM\\CurrentControlSet\\Services\\disk\\Enum\r\n    Count    REG_DWORD    0x1\r\n    NextInstance    REG_DWORD    0x1\r\n"
	for i, id := range ids {
		out += "    " + string(rune('0'+i)) + "    REG_SZ    " + id + "\r\n"
	}
	return out
}

const (
	nvmeDisk    = `SCSI\Disk&Ven_NVMe&Prod_Samsung_SSD_980\5&1&0&000000`
	virtualDisk = `SCSI\Disk&Ven_Msft&Prod_Virtual_Disk\2&1f4adffe&0&000001`
	spaceDisk   = `STORAGE\Disk\{f1a2b3c4-0000-0000-0000-000000000000}`
)

func windows(disks ...string) *fakeSystem {
	ntfs := func(s fsStat) fsStat { s.kind = 0x5346544e; return s }
	return &fakeSystem{
		os: hostWindows,
		cmds: map[string]cmdResult{
			"mountvol": {out: mountvolUsage +
				"    \\\\?\\Volume{11111111-0000-0000-0000-000000000000}\\\r\n        C:\\\r\n\r\n" +
				"    \\\\?\\Volume{22222222-0000-0000-0000-000000000000}\\\r\n        *** NO MOUNT POINTS ***\r\n\r\n" +
				"    \\\\?\\Volume{33333333-0000-0000-0000-000000000000}\\\r\n        C:\\mounts\\data\\\r\n        D:\\\r\n\r\n"},
			"net use": {out: "New connections will be remembered.\r\n\r\n\r\nStatus       Local     Remote                    Network\r\n\r\n" +
				"-------------------------------------------------------------------------------\r\n" +
				"OK           Z:        \\\\nas\\my media          Microsoft Windows Network\r\nThe command completed successfully.\r\n"},
			"reg query": {out: enum(disks...)},
		},
		stats: map[string]fsStat{
			`C:\`: ntfs(gbStat(1000, 400, 400)),
			`D:\`: ntfs(gbStat(2000, 500, 450)),
			`Z:\`: ntfs(gbStat(8000, 3000, 3000)),
		},
	}
}

func TestWindows(t *testing.T) {
	stdout, stderr, err := execute(windows(nvmeDisk), "--explain")
	require.NoError(t, err)
	assert.Empty(t, stderr)
	assert.Regexp(t, `(?m)^C: +1\.00 TB +600 GB +400 GB +60% +exact +C:\\$`, stdout)
	assert.Regexp(t, `(?m)^D: +1\.95 TB +1\.50 TB +450 GB +77% +exact +D:\\$`, stdout, "one volume with two mount points is one row, and a quota is not free space")
	assert.Regexp(t, `(?m)^\\\\nas\\my media +8\.00 TB .* UNVERIFIED +Z:\\ +remote filesystem`, stdout)
	assert.Contains(t, stdout, "C:: ntfs, exact")
	assert.Contains(t, stdout, "Explorer Size")
	assert.NotContains(t, stdout, "df Size")
}

func TestWindowsVirtualDisks(t *testing.T) {
	trustOf := func(disks ...string) (trust, string) {
		r := find(t, mustCollect(t, windows(disks...)), "C:")
		return r.trust, notes(r)
	}
	got, _ := trustOf(virtualDisk, virtualDisk)
	assert.Equal(t, trustExact, got, "every disk of a virtual machine is virtual")
	got, note := trustOf(nvmeDisk, virtualDisk)
	assert.Equal(t, trustEstimate, got)
	assert.Contains(t, note, "a virtual disk is attached")
	got, note = trustOf(nvmeDisk, spaceDisk)
	assert.Equal(t, trustEstimate, got)
	assert.Contains(t, note, "Storage Space")

	sys := windows(nvmeDisk)
	sys.cmds["reg query"] = cmdResult{err: errors.New("denied")}
	assert.Contains(t, notes(find(t, mustCollect(t, sys), "C:")), "did not say what disks it has")
}

func TestWindowsTypeComesFromFsutilWhenStatfsHasNone(t *testing.T) {
	sys := windows(nvmeDisk)
	sys.stats[`C:\`] = gbStat(1000, 400, 400)
	sys.cmds["fsutil fsinfo"] = cmdResult{out: "Volume Name : exFAT\r\nVolume Serial Number : 0x1\r\nMax Component Length : 255\r\nFile System Name : NTFS\r\nIs ReadWrite\r\n"}
	r := find(t, mustCollect(t, sys), "C:")
	assert.Equal(t, "ntfs", r.kind, "a volume label that reads like a type is not the type")
	assert.Equal(t, trustExact, r.trust, notes(r))

	sys.cmds["fsutil fsinfo"] = cmdResult{out: "File System Name : ZFS\r\n"}
	assert.Equal(t, trustUnverified, find(t, mustCollect(t, sys), "C:").trust)
}

func TestWindowsFailures(t *testing.T) {
	sys := windows(nvmeDisk)
	delete(sys.stats, `D:\`)
	sys.stats[`C:\`] = gbStat(1000, 400, 400)
	sys.cmds["net use"] = cmdResult{err: errors.New("no network")}
	rep := mustCollect(t, sys)
	assert.True(t, find(t, rep, "D:").unknown)
	assert.Contains(t, notes(find(t, rep, "C:")), "the filesystem type is not one the tool knows")
	assert.Equal(t, []string{"net use failed, so network drives are missing from this report: no network"}, rep.problems)

	sys.cmds["mountvol"] = cmdResult{err: errors.New("boom")}
	_, _, err := execute(sys)
	assert.ErrorContains(t, err, "cannot list the volumes: boom")
	sys.cmds["mountvol"] = cmdResult{out: mountvolUsage}
	_, _, err = execute(sys)
	assert.ErrorContains(t, err, "cannot read the output of mountvol")
}

func TestOtherHosts(t *testing.T) {
	_, _, err := execute(&fakeSystem{os: "plan9"})
	assert.ErrorContains(t, err, "does not know how to list the volumes of plan9")
}

func TestReadOnlyFilesystemOnLinux(t *testing.T) {
	sys := machine(t)
	sys.files["/proc/self/mountinfo"] = "1 0 8:1 / /boot ro - vfat /dev/sda1 ro,fmask=0177\n2 0 8:2 / /mnt/disk1 ro - xfs /dev/sdb1 rw\n"
	sys.cmds = nil
	rep := mustCollect(t, sys)
	assert.Zero(t, find(t, rep, "sda1").free)
	assert.NotZero(t, find(t, rep, "sdb1").free, "a read-only bind mount leaves the filesystem writable")
}
