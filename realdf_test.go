package main

import (
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func figures(r row) []string {
	u := unitDecimal
	return []string{u.format(r.capacity()), u.format(r.used), u.format(r.free), formatPercent(r.used, r.capacity())}
}

func TestPoolsMatchTheMachine(t *testing.T) {
	rep := mustCollect(t, machine(t))

	cases := map[string][]string{
		"ssdpool":    {"7.86 TB", "6.70 TB", "1.16 TB", "85%"},
		"cache":      {"483 GB", "428 GB", "54.9 GB", "89%"},
		"nobrakes":   {"1.93 TB", "1.03 TB", "904 GB", "53%"},
		"agent-host": {"1.16 TB", "877 kB", "1.16 TB", "0%"},
	}
	for name, want := range cases {
		r := find(t, rep, name)
		assert.Equal(t, want, figures(r), name)
		assert.Equal(t, trustExact, r.trust, "%s: %s", name, notes(r))
	}

	ssd := find(t, rep, "ssdpool")
	assert.Equal(t, uint64(6695585142101), ssd.used, "allocated x 32/48")
	assert.Equal(t, uint64(1162785903829), ssd.free, "available x (32/48)/(341/512)")
	assert.Equal(t, "zfs raidz1 (3 wide)", ssd.kind)
	assert.Equal(t, "/mnt/ssdpool", ssd.mount)
	assert.Equal(t, []string{"7.15 TiB", "6.09 TiB", "1.06 TiB"},
		[]string{unitBinary.format(ssd.capacity()), unitBinary.format(ssd.used), unitBinary.format(ssd.free)})
}

func TestNestedPoolIsCappedAndLeftOutOfTotal(t *testing.T) {
	rep := mustCollect(t, machine(t))
	inner, outer := find(t, rep, "agent-host"), find(t, rep, "ssdpool")

	assert.True(t, inner.nested)
	assert.Equal(t, "ssdpool", inner.host)
	assert.Equal(t, outer.free, inner.free, "the host has less free space than the nested pool claims")
	assert.Contains(t, notes(inner), "inside ssdpool, which limits its free space; not added to the total")

	var want uint64
	for _, r := range rep.rows {
		if r.name != "agent-host" {
			want += r.capacity()
		}
	}
	assert.Equal(t, want, rep.total.capacity())
	assert.Contains(t, notes(rep.total), "nested rows left out: 1")

	for i, r := range rep.rows {
		if r.name == "agent-host" {
			assert.Equal(t, "ssdpool", rep.rows[i-1].name, "a nested row sits under its host")
			assert.Equal(t, 1, r.depth)
		}
	}
}

func TestRowsAndOrder(t *testing.T) {
	rep := mustCollect(t, machine(t))
	var names []string
	for _, r := range rep.rows {
		names = append(names, r.name)
	}
	// Union views, overlays, RAM filesystems, read-only images and repeat mounts get no row.
	assert.Equal(t, []string{"cache", "nobrakes", "ssdpool", "agent-host", "sda1", "md1p1", "md9p1"}, names)

	disk9 := find(t, rep, "md9p1")
	assert.Equal(t, uint64(876492544*4096), disk9.used)
	assert.Equal(t, uint64(90000000*4096), disk9.free, "space reserved for root is not free")
	assert.Equal(t, trustExact, disk9.trust)
	assert.Equal(t, "xfs", disk9.kind)
}

func TestNestedStorageThatCannotBeTraced(t *testing.T) {
	t.Run("loop ioctl fails", func(t *testing.T) {
		sys := machine(t)
		sys.loops = nil
		r := find(t, mustCollect(t, sys), "agent-host")
		assert.Equal(t, trustUnverified, r.trust)
		assert.Contains(t, notes(r), "cannot find what holds /dev/loop2")
		assert.False(t, r.nested)
	})
	t.Run("host is not in the report", func(t *testing.T) {
		sys := machine(t)
		sys.loops["/dev/loop2"] = devID{0, 22}
		r := find(t, mustCollect(t, sys), "agent-host")
		assert.Equal(t, trustUnverified, r.trust)
		assert.Contains(t, notes(r), "its backing file is on /dev/shm (tmpfs), which is not in this report")
	})
	t.Run("host device is unknown", func(t *testing.T) {
		sys := machine(t)
		sys.loops["/dev/loop2"] = devID{9, 9}
		assert.Contains(t, notes(find(t, mustCollect(t, sys), "agent-host")), "device 9:9")
	})
}

func pools(t *testing.T, sys *fakeSystem, list, zfs, props string) report {
	t.Helper()
	sys.cmds["zpool list"] = cmdResult{out: list}
	sys.cmds["zfs list"] = cmdResult{out: zfs}
	sys.cmds["zpool get"] = cmdResult{out: props}
	return mustCollect(t, sys)
}

const gib = 1 << 30

func TestOtherPoolLayouts(t *testing.T) {
	t.Run("mirror", func(t *testing.T) {
		list := "tank\t1000000000000\t400000000000\t600000000000\t-\t-\t0\t40\t1.00\tONLINE\t-\n" +
			"\tmirror-0\t1000000000000\t400000000000\t600000000000\t-\t-\t0\t40\t-\tONLINE\n" +
			"\t/dev/sda1\t1001000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sdb1\t1001000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n"
		avail := uint64(600000000000 - 1000000000000/32)
		r := find(t, pools(t, machine(t), list, "tank\t400000000000\t"+utoa(avail)+"\n", "tank\tashift\t12\n"), "tank")
		assert.Equal(t, trustExact, r.trust, notes(r))
		assert.Equal(t, "zfs mirror (2 way)", r.kind)
		assert.Equal(t, uint64(400000000000), r.used)
		assert.Equal(t, avail, r.free)
		assert.Equal(t, uint64(2002000000000), r.math[0].bytes, "both drives are installed")
		assert.Equal(t, uint64(1001000000000), r.math[2].bytes, "one drive is redundancy")
	})

	t.Run("file vdev on a listed filesystem", func(t *testing.T) {
		list := "img\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\t/mnt/disk1/pool.img\t10100000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n"
		sys := machine(t)
		sys.fileDevs = map[string]devID{"/mnt/disk1/pool.img": {251, 0}}
		r := find(t, pools(t, sys, list, "img\t1000000000\t8687500000\n", ""), "img")
		assert.Equal(t, "md1p1", r.host)
		assert.Equal(t, trustExact, r.trust, notes(r))
		assert.Contains(t, notes(r), "inside md1p1; not added to the total")
	})

	t.Run("file vdev that cannot be read", func(t *testing.T) {
		list := "img\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\t/gone/pool.img\t10100000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n"
		r := find(t, pools(t, machine(t), list, "img\t1000000000\t8687500000\n", ""), "img")
		assert.Equal(t, trustUnverified, r.trust)
	})

	t.Run("block device outside /dev and zvol", func(t *testing.T) {
		list := "a\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\t/custom/disk\t10100000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n" +
			"b\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\t/dev/zd16\t10100000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n"
		sys := machine(t)
		sys.blockDev = []string{"/custom/disk"}
		rep := pools(t, sys, list, "a\t1000000000\t8687500000\nb\t1000000000\t8687500000\n", "")
		assert.Equal(t, trustExact, find(t, rep, "a").trust)
		assert.Contains(t, notes(find(t, rep, "b")), "/dev/zd16 is a zvol")
	})

	t.Run("classes, logs and spares", func(t *testing.T) {
		list := "tank\t2000000000000\t400000000000\t1600000000000\t-\t-\t0\t40\t1.00\tONLINE\t-\n" +
			"\t/dev/sda1\t1001000000000\t200000000000\t800000000000\t-\t-\t0\t40\t-\tONLINE\n" +
			"special      -      -      -        -         -      -      -      -         -\n" +
			"\t/dev/sdb1\t1001000000000\t200000000000\t800000000000\t-\t-\t0\t40\t-\tONLINE\n" +
			"logs      -      -      -        -         -      -      -      -         -\n" +
			"\t/dev/sdc1\t5000000000\t0\t5000000000\t-\t-\t0\t0\t-\tONLINE\n" +
			"cache      -      -      -        -         -      -      -      -         -\n" +
			"\t/dev/sdd1\t5000000000\t100\t4999999900\t-\t-\t0\t0\t-\tONLINE\n" +
			"spare      -      -      -        -         -      -      -      -         -\n" +
			"\t/dev/sde1\t-\t-\t-\t-\t-\t-\t-\t-\tAVAIL\n"
		r := find(t, pools(t, machine(t), list, "tank\t400000000000\t1537500000000\n", ""), "tank")
		assert.Equal(t, trustEstimate, r.trust)
		assert.Equal(t, uint64(400000000000), r.used, "log, cache and spare devices add nothing")
		assert.Contains(t, notes(r), "the special vdev holds only metadata or small blocks")
		assert.Contains(t, notes(r), "log devices are not capacity")
	})

	t.Run("mixed data fractions", func(t *testing.T) {
		list := "tank\t13000000000000\t0\t13000000000000\t-\t-\t0\t0\t1.00\tONLINE\t-\n" +
			"\traidz1-0\t12000000000000\t0\t12000000000000\t-\t-\t0\t0\t-\tONLINE\n" +
			"\t/dev/sda1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sdb1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sdc1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sdd1\t1000000000000\t0\t1000000000000\t-\t-\t0\t0\t-\tONLINE\n"
		dspace := uint64(12000000000000/512*341 + 1000000000000)
		avail := dspace - 128*gib
		r := find(t, pools(t, machine(t), list, "tank\t0\t"+utoa(avail)+"\n", "tank\tashift\t12\n"), "tank")
		assert.Equal(t, trustEstimate, r.trust)
		assert.Contains(t, notes(r), "different data fractions")
		assert.Equal(t, "zfs raidz1 (3 wide) + single disk", r.kind)
		assert.InDelta(t, float64(avail)*1.0009, float64(r.free), float64(avail)*0.0002)
	})

	t.Run("layouts the tool does not handle", func(t *testing.T) {
		list := "d\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\tdraid1:2d:4c:0s-0\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n" +
			"\t/dev/sda1\t4000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"r\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\traidz1-0\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n" +
			"\treplacing-0\t-\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sda1\t4000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"n\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t1.00\tONLINE\t-\n" +
			"\traidz2-0\t10000000000\t1000000000\t9000000000\t-\t-\t0\t10\t-\tONLINE\n" +
			"\t/dev/sda1\t4000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"\t/dev/sdb1\t4000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
			"e\t0\t0\t0\t-\t-\t0\t0\t1.00\tONLINE\t-\n"
		rep := pools(t, machine(t), list, "d\t1\t1\nr\t1\t1\nn\t1\t1\ne\t0\t0\n", "")
		assert.Contains(t, notes(find(t, rep, "d")), "vdev layout draid1:2d:4c:0s-0 is not handled")
		assert.Contains(t, notes(find(t, rep, "r")), "has member replacing-0")
		assert.Contains(t, notes(find(t, rep, "n")), "too few for its parity")
		assert.Contains(t, notes(find(t, rep, "e")), "no data vdevs")
		for _, name := range []string{"d", "r", "n", "e"} {
			assert.Equal(t, trustUnverified, find(t, rep, name).trust, name)
		}
	})
}

func raidzPool(avail uint64) (list, zfs string) {
	list = "tank\t12000000000000\t6000000000000\t6000000000000\t-\t-\t0\t50\t1.00\tONLINE\t-\n" +
		"\traidz1-0\t12000000000000\t6000000000000\t6000000000000\t-\t-\t0\t50\t-\tONLINE\n" +
		"\t/dev/sda1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
		"\t/dev/sdb1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n" +
		"\t/dev/sdc1\t4000000000000\t-\t-\t-\t-\t-\t-\t-\tONLINE\n"
	return list, "tank\t4000000000000\t" + utoa(avail) + "\n"
}

func TestPoolsThatAreOnlyEstimates(t *testing.T) {
	healthy := uint64(6000000000000/512*341 - 128*gib)

	t.Run("healthy pool is exact", func(t *testing.T) {
		list, zfs := raidzPool(healthy)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t12\ntank\tfeature@raidz_expansion\tenabled\n"), "tank")
		assert.Equal(t, trustExact, r.trust, notes(r))
	})
	t.Run("raidz expansion", func(t *testing.T) {
		list, zfs := raidzPool(healthy)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t12\ntank\tfeature@raidz_expansion\tactive\n"), "tank")
		assert.Equal(t, trustEstimate, r.trust)
		assert.Contains(t, notes(r), "raidz expansion")
	})
	t.Run("ashift not recorded", func(t *testing.T) {
		list, zfs := raidzPool(healthy)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t0\n"), "tank")
		assert.Equal(t, trustEstimate, r.trust)
		assert.Contains(t, notes(r), "assumed 12")
	})
	t.Run("ashift out of range", func(t *testing.T) {
		list, zfs := raidzPool(healthy)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t17\n"), "tank")
		assert.Equal(t, trustUnverified, r.trust)
	})
	t.Run("reservation hides space", func(t *testing.T) {
		list, zfs := raidzPool(healthy - 500*gib)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t12\n"), "tank")
		assert.Equal(t, trustEstimate, r.trust)
		assert.Contains(t, notes(r), "ZFS holds back 674 GB where about 137 GB is normal")
	})
	t.Run("more available than the pool can hold", func(t *testing.T) {
		list, zfs := raidzPool(healthy + 500*gib)
		r := find(t, pools(t, machine(t), list, zfs, "tank\tashift\t12\n"), "tank")
		assert.Contains(t, notes(r), "ZFS holds back a negative amount")
	})
	t.Run("no root dataset", func(t *testing.T) {
		list, _ := raidzPool(healthy)
		rep := pools(t, machine(t), list, "", "tank\tashift\t12\n")
		r := find(t, rep, "tank")
		assert.Equal(t, trustUnverified, r.trust)
		assert.Equal(t, uint64(4000000000000), r.free)
		assert.Equal(t, trustUnverified, rep.total.trust, "the total is as weak as its weakest row")
	})
}

func TestFilesystemRows(t *testing.T) {
	sys := machine(t)
	sys.files["/proc/self/mountinfo"] = strings.Join([]string{
		`1 0 259:2 / / rw - ext4 /dev/nvme0n1p2 rw`,
		`2 1 259:2 /var/sub /mnt/bind rw - ext4 /dev/nvme0n1p2 rw`,
		`3 1 0:60 / /mnt/nas rw - nfs4 nas:/export rw`,
		`4 1 0:61 / /mnt/b rw - btrfs /dev/sdx1 rw`,
		`5 1 8:32 / /mnt/denied rw - ext4 /dev/sdc1 rw`,
		`6 1 0:62 / /mnt/stale rw - cifs //server/share rw`,
		`7 1 7:5 / /mnt/My\040Image rw - ext4 /dev/loop5 rw`,
		`8 1 8:48 / /mnt/disk10 rw - xfs /dev/sdd1 rw`,
		`9 1 8:64 / /mnt/disk2 rw - xfs /dev/sde1 rw`,
	}, "\n")
	st := fsStat{blocks: 1000, bfree: 500, bavail: 400, frsize: 4096}
	sys.stats = map[string]fsStat{"/": st, "/mnt/nas": st, "/mnt/b": st, "/mnt/My Image": st, "/mnt/disk10": st, "/mnt/disk2": st}
	sys.hang = []string{"/mnt/stale"}
	sys.loops = map[string]devID{"/dev/loop5": {259, 2}}
	sys.cmds = nil

	rep, err := collectWith(sys, unitDecimal, 50*time.Millisecond)
	require.NoError(t, err)
	assert.Empty(t, rep.problems, "a machine with no ZFS and no zpool command is complete")

	var names []string
	for _, r := range rep.rows {
		names = append(names, r.name)
	}
	assert.Equal(t, []string{"nvme0n1p2", "loop5", "sdx1", "sdc1", "sde1", "sdd1", "nas:/export", "//server/share"}, names)

	root := find(t, rep, "nvme0n1p2")
	assert.Equal(t, "/", root.mount, "the mount of the whole filesystem wins over a bind mount")
	assert.Equal(t, uint64(500*4096), root.used)
	assert.Equal(t, uint64(400*4096), root.free)

	assert.Contains(t, notes(find(t, rep, "nas:/export")), "remote filesystem")
	assert.Equal(t, trustUnverified, find(t, rep, "nas:/export").trust)
	assert.Equal(t, trustEstimate, find(t, rep, "sdx1").trust)
	assert.Contains(t, notes(find(t, rep, "sdc1")), "cannot measure it: permission denied")
	assert.Contains(t, notes(find(t, rep, "//server/share")), "statfs did not answer")

	img := find(t, rep, "loop5")
	assert.Equal(t, "/mnt/My Image", img.mount)
	assert.Equal(t, "nvme0n1p2", img.host)
	assert.Equal(t, "inside nvme0n1p2; not added to the total", notes(img))
}

func TestCoveredMountIsNotMeasured(t *testing.T) {
	sys := machine(t)
	sys.files["/proc/self/mountinfo"] += "80 1 8:99 / /mnt/disk1 rw - ext4 /dev/sdz1 rw\n"
	rep := mustCollect(t, sys)

	hidden := find(t, rep, "md1p1")
	assert.Equal(t, trustUnverified, hidden.trust)
	assert.Zero(t, hidden.capacity(), "the figures of the covering filesystem must not show here")
	assert.Contains(t, notes(hidden), "another mount covers its mount point")
	assert.Equal(t, trustExact, find(t, rep, "sdz1").trust)
}

func TestNestedStorageIsNoSurerThanItsHost(t *testing.T) {
	sys := machine(t)
	sys.files["/proc/self/mountinfo"] += "80 1 0:60 / /mnt/nas rw - nfs4 nas:/export rw\n"
	// The server claims more free space than the pool, so it sets no limit.
	sys.stats["/mnt/nas"] = fsStat{blocks: 1 << 32, bfree: 1 << 32, bavail: 1 << 32, frsize: 4096}
	sys.loops["/dev/loop2"] = devID{0, 60}

	r := find(t, mustCollect(t, sys), "agent-host")
	assert.Equal(t, "nas:/export", r.host)
	assert.Equal(t, trustUnverified, r.trust)
	assert.Contains(t, notes(r), "the figures of nas:/export are not exact")
	assert.NotContains(t, notes(r), "limits its free space")
}

func TestUnknownSizeIsNeverPrintedAsZero(t *testing.T) {
	sys := machine(t)
	delete(sys.stats, "/mnt/disk9")
	sys.loops["/dev/loop2"] = devID{251, 8} // agent-host sits on the disk that cannot be measured
	stdout, _, err := execute(sys, "--explain")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^md9p1 +unknown +unknown +unknown +- +UNVERIFIED +/mnt/disk9 +cannot measure it: permission denied$`, stdout)
	assert.Regexp(t, `(?m)^  agent-host +1\.93 TB .* UNVERIFIED .*the free space of md9p1 is unknown`, stdout)
	assert.Regexp(t, `(?m)^TOTAL .* UNVERIFIED .*nested rows left out: 1; rows of unknown size left out: 1$`, stdout)
}

func TestUnavailablePoolDoesNotHideTheOthers(t *testing.T) {
	sys := machine(t)
	list := sys.cmds["zpool list"].out +
		"broken\t-\t-\t-\t-\t-\t-\t-\t-\tUNAVAIL\t-\n" +
		"\t/dev/sdy1\t-\t-\t-\t-\t-\t-\t-\t-\tUNAVAIL\n"
	sys.cmds["zpool list"] = cmdResult{out: list}
	rep := mustCollect(t, sys)

	broken := find(t, rep, "broken")
	assert.Equal(t, trustUnverified, broken.trust)
	assert.True(t, broken.unknown)
	assert.Contains(t, notes(broken), "the pool is not available")
	assert.Equal(t, trustExact, find(t, rep, "ssdpool").trust)
	assert.Equal(t, trustUnverified, rep.total.trust)
}

func TestZFSFailuresAreLoud(t *testing.T) {
	t.Run("zpool is missing on a machine with ZFS mounts", func(t *testing.T) {
		sys := machine(t)
		sys.cmds = nil
		stdout, stderr, err := execute(sys)
		assert.ErrorIs(t, err, errIncomplete)
		assert.Contains(t, stderr, "zpool list failed, so ZFS pools are missing from this report")
		assert.Contains(t, stdout, "md1p1", "the other rows still print")
	})
	t.Run("zpool fails with a message", func(t *testing.T) {
		sys := machine(t)
		sys.cmds["zpool list"] = cmdResult{err: &exec.ExitError{Stderr: []byte("permission denied\n")}}
		rep := mustCollect(t, sys)
		assert.Equal(t, []string{"zpool list failed, so ZFS pools are missing from this report: permission denied"}, rep.problems)
	})
	t.Run("zpool output cannot be read", func(t *testing.T) {
		sys := machine(t)
		sys.cmds["zpool list"] = cmdResult{out: "garbage\n"}
		assert.Len(t, mustCollect(t, sys).problems, 1)
	})
	t.Run("zfs list and zpool get fail", func(t *testing.T) {
		sys := machine(t)
		sys.cmds["zfs list"] = cmdResult{err: errors.New("boom")}
		sys.cmds["zpool get"] = cmdResult{err: errors.New("bang")}
		rep := mustCollect(t, sys)
		assert.Len(t, rep.problems, 2)
		assert.Equal(t, trustUnverified, find(t, rep, "ssdpool").trust)
	})
	t.Run("zfs list output cannot be read", func(t *testing.T) {
		sys := machine(t)
		sys.cmds["zfs list"] = cmdResult{out: "ssdpool\tx\ty\n"}
		assert.Len(t, mustCollect(t, sys).problems, 1)
	})
	t.Run("mount table is missing", func(t *testing.T) {
		_, _, err := execute(&fakeSystem{})
		assert.ErrorContains(t, err, "cannot read the mount table")
	})
	t.Run("mount table cannot be read", func(t *testing.T) {
		sys := machine(t)
		sys.files["/proc/self/mountinfo"] = "nonsense\n"
		_, err := collect(sys, unitDecimal)
		assert.Error(t, err)
	})
}

func utoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestParsers(t *testing.T) {
	for _, bad := range []string{
		"logs      -      -\n",
		"\t/dev/sda\t1\t2\t3\n",
		"tank\tx\t1\t2\n",
		"tank\t1\t2\t3\n\t/dev/sda\t1\t2\n",
		"tank\t1\t2\t3\n\t/dev/sda\t1\tx\t3\n",
		"tank\t1\t2\t3\n\t/dev/sda\t1\t-\t-\n",
	} {
		_, err := parseZpoolList(bad)
		assert.Error(t, err, "%q", bad)
	}
	for _, bad := range []string{"1 0 x:y / / rw - ext4 /dev/a rw", "1 0 8:1 / / rw ext4 /dev/a rw", "1 0 8 / / rw - ext4 /dev/a rw"} {
		_, err := parseMountinfo(bad)
		assert.Error(t, err, "%q", bad)
	}
	_, err := parseZfsList("a\tb\n")
	require.Error(t, err)
	assert.Empty(t, parseZpoolGet("junk\n"))
}

func TestRaidzMath(t *testing.T) {
	assert.Equal(t, vdevMath{d: 32, t: 48, deflate: 341}, raidzMath(1, 3, 12), "3 wide raidz1")
	assert.Equal(t, vdevMath{d: 32, t: 44, deflate: 372}, raidzMath(1, 4, 12), "4 wide raidz1 rounds up to a multiple of 2")
	assert.Equal(t, vdevMath{d: 32, t: 48, deflate: 341}, raidzMath(2, 6, 12), "6 wide raidz2")
	assert.Equal(t, vdevMath{d: 256, t: 384, deflate: 341}, raidzMath(1, 3, 9), "3 wide raidz1 with 512 byte sectors")
	assert.Equal(t, vdevMath{d: 32, t: 44, deflate: 372}, raidzMath(3, 11, 12), "11 wide raidz3")
}

func TestSlopAndHelpers(t *testing.T) {
	assert.Equal(t, uint64(128*gib), expectedSlop(8000*gib), "capped at 128 GiB")
	assert.Equal(t, uint64(10*gib), expectedSlop(320*gib), "1/32 of the pool")
	assert.Equal(t, uint64(128<<20), expectedSlop(1*gib), "at least 128 MiB")
	assert.Equal(t, uint64(50<<20), expectedSlop(100<<20), "never more than half of the pool")

	assert.Equal(t, ^uint64(0), mulDiv(1<<63, 4, 1))
	assert.Equal(t, ^uint64(0), mulDiv(1, 1, 0))
	assert.Equal(t, uint64(0), sub(1, 2))
	assert.True(t, naturalLess("/mnt/disk2", "/mnt/disk10"))
	assert.False(t, naturalLess("/mnt/disk10", "/mnt/disk2"))
	assert.True(t, naturalLess("a1", "a1b"))
	assert.True(t, naturalLess("a", "b"))
}
