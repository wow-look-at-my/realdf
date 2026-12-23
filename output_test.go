package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wow-look-at-my/testify/assert"
	"github.com/wow-look-at-my/testify/require"
)

func TestUnits(t *testing.T) {
	cases := []struct {
		n       uint64
		decimal string
		binary  string
	}{
		{0, "0 B", "0 B"},
		{999, "999 B", "999 B"},
		{1000, "1.00 kB", "1000 B"},
		{1024, "1.02 kB", "1.00 KiB"},
		{876544, "877 kB", "856 KiB"},
		{54880526336, "54.9 GB", "51.1 GiB"},
		{999600000000, "1.00 TB", "931 GiB"},
		{7858371021347, "7.86 TB", "7.15 TiB"},
		{11991548690432, "12.0 TB", "10.9 TiB"},
		{1 << 40, "1.10 TB", "1.00 TiB"},
		{1099511627775, "1.10 TB", "1.00 TiB"},
		{^uint64(0), "18.4 EB", "16.0 EiB"},
	}
	for _, c := range cases {
		assert.Equal(t, c.decimal, unitDecimal.format(c.n), "%d decimal", c.n)
		assert.Equal(t, c.binary, unitBinary.format(c.n), "%d binary", c.n)
	}
	assert.Equal(t, "11991548690432 B", unitBytes.format(11991548690432))
	assert.Equal(t, "85%", formatPercent(6695585142101, 7858371021347))
	assert.Equal(t, "-", formatPercent(0, 0))
	assert.Equal(t, unitDecimal, unitBinary.other())
	assert.Equal(t, unitBinary, unitDecimal.other())
	assert.Equal(t, "exact estimate UNVERIFIED", trustExact.String()+" "+trustEstimate.String()+" "+trustUnverified.String())
}

func TestTable(t *testing.T) {
	stdout, stderr, err := execute(machine(t))
	require.NoError(t, err)
	assert.Empty(t, stderr)

	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	assert.Equal(t, "STORAGE       CAPACITY     USED     FREE  USED%  CHECK  MOUNT          NOTES", lines[0])
	assert.Equal(t, "ssdpool        7.86 TB  6.70 TB  1.16 TB    85%  exact  /mnt/ssdpool", lines[3])
	assert.Equal(t, "  agent-host   1.16 TB   877 kB  1.16 TB     0%  exact  -              inside ssdpool, which limits its free space; not added to the total", lines[4])
	assert.Equal(t, "", lines[len(lines)-2], "a blank line sets the total apart")
	assert.True(t, strings.HasPrefix(lines[len(lines)-1], "TOTAL "), lines[len(lines)-1])
	assert.NotContains(t, stdout, "what other tools claim")
	// A bare "T" names no unit.
	assert.NotRegexp(t, `\d ?[KMGT]\b`, stdout)
}

func TestUnverifiedRowIsMarkedInTheTable(t *testing.T) {
	sys := machine(t)
	sys.loops = nil
	stdout, _, err := execute(sys)
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^agent-host .* UNVERIFIED .* cannot find what holds /dev/loop2`, stdout)
	assert.Regexp(t, `(?m)^TOTAL .* UNVERIFIED`, stdout)
}

func TestUnitFlags(t *testing.T) {
	stdout, _, err := execute(machine(t), "--binary")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^ssdpool +7\.15 TiB +6\.09 TiB +1\.06 TiB +85%`, stdout)

	stdout, _, err = execute(machine(t), "-b")
	require.NoError(t, err)
	assert.Regexp(t, `(?m)^ssdpool +7858371021347 B +6695585142101 B +1162785879246 B +85%`, stdout)

	_, _, err = execute(machine(t), "--binary", "--bytes")
	require.Error(t, err)
	_, _, err = execute(machine(t), "extra")
	require.Error(t, err)
}

func TestExplain(t *testing.T) {
	stdout, _, err := execute(machine(t), "--explain")
	require.NoError(t, err)
	_, section, ok := strings.Cut(stdout, "\nssdpool: zfs raidz1 (3 wide), exact\n")
	require.True(t, ok, stdout)
	section, _, _ = strings.Cut(section, "\n\n")

	want := `    drives installed                  12.0 TB  (10.9 TiB) 3 devices
  - labels, alignment, size mismatch  10.8 GB
  - redundancy                        4.00 TB  raidz1 (3 wide)
  - held back by ZFS                   136 GB  slop space and reservations
  = capacity                          7.86 TB  (7.15 TiB)
    used                              6.70 TB  zpool ALLOC 10.0 TB x 32/48
    free                              1.16 TB  zfs AVAIL 1.16 TB x (32/48) / (341/512)
    counted twice by zfs USED         1.47 TB  dedup or clones; these bytes are not on disk
  what other tools claim:
    zpool list SIZE   12.0 TB  (10.9 TiB) includes parity and the reserve
    zpool list ALLOC  10.0 TB  includes parity
    zpool list FREE   1.95 TB  includes parity and the reserve
    zfs list USED     8.16 TB  counts a shared block once per reference
    zfs list AVAIL    1.16 TB  uses the rounded deflate ratio
    df Size           7.37 TB  (6.71 TiB)
    df Used           6.21 TB
    df Avail          1.16 TB`
	assert.Equal(t, want, section)

	assert.Contains(t, stdout, "free, limited by ssdpool")
	assert.Contains(t, stdout, "note: inside ssdpool, which limits its free space")
	assert.Contains(t, stdout, "device size            4.00 TB  (3.64 TiB) /dev/mapper/md1p1")
	assert.Contains(t, stdout, "- reserved for root")

	stdout, _, err = execute(machine(t), "-x", "-b")
	require.NoError(t, err)
	assert.Contains(t, stdout, "drives installed                  12002307342336 B  3 devices")
}

func TestRealSystem(t *testing.T) {
	sys := realSystem{}
	file := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	data, err := sys.readFile(file)
	require.NoError(t, err)
	assert.Equal(t, "x", string(data))

	out, err := sys.run(context.Background(), "echo", "hello")
	require.NoError(t, err)
	assert.Equal(t, "hello\n", string(out))

	st, err := sys.statfs(filepath.Dir(file))
	require.NoError(t, err)
	assert.NotZero(t, st.blocks)
	assert.NotZero(t, st.frsize)
	_, err = sys.statfs(file + ".missing")
	require.Error(t, err)

	_, regular, err := sys.statFile(file)
	require.NoError(t, err)
	assert.True(t, regular)
	_, regular, err = sys.statFile(filepath.Dir(file))
	require.NoError(t, err)
	assert.False(t, regular)
	_, _, err = sys.statFile(file + ".missing")
	require.Error(t, err)

	_, err = sys.loopBacking(file)
	require.Error(t, err, "a regular file is not a loop device")
	_, err = sys.loopBacking(file + ".missing")
	require.Error(t, err)

	// The real machine must give a report, whatever storage it has.
	_, err = collect(sys, unitDecimal)
	require.NoError(t, err)
}
