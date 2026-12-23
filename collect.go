// collect.go holds collect.

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	commandTimeout = 10 * time.Second
	statfsTimeout  = 3 * time.Second
)

var errCovered = errors.New("another mount covers its mount point")

type report struct {
	rows     []row
	total    row
	problems []string // failures that make the report incomplete
}

type cmdResult struct {
	out string
	err error
}

// collect reads the machine and builds the report. It walks no directories.
func collect(sys system, units unitMode) (report, error) {
	return collectWith(sys, units, statfsTimeout)
}

func collectWith(sys system, units unitMode, statfsWait time.Duration) (report, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	commands := [][]string{
		{"zpool", "list", "-HpvP"},
		{"zfs", "list", "-Hp", "-d", "0", "-o", "name,used,available"},
		{"zpool", "get", "-Hp", "-o", "name,property,value", "ashift,feature@raidz_expansion"},
	}
	var results []cmdResult
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		results = runAll(ctx, sys, commands...)
	}()
	mounts, problems, err := readMounts(ctx, sys)
	wg.Wait()
	if err != nil {
		return report{}, err
	}

	rep := report{problems: problems}
	rep.rows = zfsRows(results, mounts, units, &rep)
	rep.rows = append(rep.rows, fsRows(sys, mounts, statfsWait)...)
	for i := range rep.rows {
		findBacking(sys, &rep.rows[i])
	}
	nest(rep.rows, mounts)
	rep.rows = order(rep.rows)
	rep.total = total(rep.rows)
	return rep, nil
}

// zfsRows builds one row per pool. A ZFS failure on a machine that has ZFS mounts is a problem, not an empty result.
func zfsRows(results []cmdResult, mounts []mount, units unitMode, rep *report) []row {
	hasZFS := false
	for _, m := range mounts {
		hasZFS = hasZFS || m.fstype == "zfs"
	}
	if err := results[0].err; err != nil {
		if hasZFS || !errors.Is(err, exec.ErrNotFound) {
			rep.problems = append(rep.problems, "zpool list failed, so ZFS pools are missing from this report: "+describe(err))
		}
		return nil
	}
	pools, err := parseZpoolList(results[0].out)
	if err != nil {
		rep.problems = append(rep.problems, err.Error()+"; ZFS pools are missing from this report")
		return nil
	}
	sets := map[string]dataset{}
	if results[1].err != nil {
		rep.problems = append(rep.problems, "zfs list failed: "+describe(results[1].err))
	} else if sets, err = parseZfsList(results[1].out); err != nil {
		rep.problems = append(rep.problems, err.Error())
	}
	props := map[string]poolProps{}
	if results[2].err != nil {
		rep.problems = append(rep.problems, "zpool get failed, so the tool assumed ashift 12: "+describe(results[2].err))
	} else {
		props = parseZpoolGet(results[2].out)
	}

	var rows []row
	for _, p := range pools {
		var ds *dataset
		if d, ok := sets[p.name]; ok {
			ds = &d
		}
		r := poolRow(p, ds, props[p.name], units)
		for _, m := range mounts {
			if m.fstype != "zfs" || (m.source != p.name && !strings.HasPrefix(m.source, p.name+"/")) {
				continue
			}
			r.devs = append(r.devs, m.dev)
			if m.source == p.name && (r.mount == "" || len(m.point) < len(r.mount)) {
				r.mount = m.point
			}
		}
		for _, v := range p.vdevs {
			for _, l := range v.leaves {
				r.backing = append(r.backing, l.path)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func describe(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return strings.TrimSpace(string(exit.Stderr))
	}
	return err.Error()
}

// fsRows builds one row per filesystem that is not ZFS. Repeat mounts of one filesystem collapse into one row.
func fsRows(sys system, mounts []mount, wait time.Duration) []row {
	type group struct {
		best     mount
		devs     []devID
		readonly bool // no mount of the storage takes a write
	}
	groups := map[string]*group{}
	var keys []string
	for _, m := range mounts {
		if !m.listed() {
			continue
		}
		g := groups[m.key()]
		if g == nil {
			g = &group{best: m, readonly: true}
			groups[m.key()] = g
			keys = append(keys, m.key())
		} else if m.better(g.best) {
			g.best = m
		}
		g.readonly = g.readonly && m.readonly
		g.devs = append(g.devs, m.dev)
	}

	rows := make([]row, len(keys))
	var wg sync.WaitGroup
	for i, key := range keys {
		g := groups[key]
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.best.readonly = g.readonly
			rows[i] = fsRow(sys, g.best, wait)
			rows[i].devs = g.devs
			if h := g.best.imageHost; h != nil {
				rows[i].hostDevs = append(rows[i].hostDevs, *h)
			}
		}()
	}
	wg.Wait()
	return rows
}

func fsRow(sys system, m mount, wait time.Duration) row {
	r := row{
		name:    m.label(),
		kind:    m.fstype,
		mount:   m.point,

	}
	if strings.HasPrefix(m.source, "/dev/") {
		r.backing = []string{m.source}
	}
	if m.covered {
		r.markUnknown("cannot measure it: " + errCovered.Error())
		return r
	}
	type answer struct {
		st  fsStat
		err error
	}
	done := make(chan answer, 1)
	go func() {
		// Another mount can cover this, and statfs then answers for the wrong
		// filesystem. Btrfs gives each subvolume its own device number, so the
		// check does not apply there. The other hosts find a covered mount in the list itself.
		if sys.host() == hostLinux && !estimateFS.Contains(m.fstype) {
			dev, _, err := sys.statFile(m.point)
			if err == nil && dev != m.dev {
				err = errCovered
			}
			if err != nil {
				done <- answer{err: err}
				return
			}
		}
		st, err := sys.statfs(m.point)
		done <- answer{st, err}
	}()
	var st fsStat
	select {
	case a := <-done:
		if a.err != nil {
			r.markUnknown("cannot measure it: " + a.err.Error())
			return r
		}
		st = a.st
	case <-time.After(wait):
		r.markUnknown("statfs did not answer")
		return r
	}

	size := st.blocks * st.frsize
	r.used = sub(st.blocks, st.bfree) * st.frsize
	r.free = st.bavail * st.frsize
	usedNote := "(blocks - bfree) x fragment size"
	if m.shared {
		// The volumes share the container, and bfree leaves out what the other volumes hold.
		r.used = sub(size, r.free)
		usedNote = "(blocks - bavail) x fragment size, for every volume of the container"
	}
	if m.fstype == "volume" {
		r.kind = windowsFS[st.kind]
		if r.kind == "" {
			r.kind = "volume"
			r.mark(trustUnverified, "the filesystem type is not one the tool knows")
		}
	}
	reserve, unwritable := sub(size, r.used+r.free), uint64(0)
	if m.readonly {
		unwritable, r.free = r.free, 0
		r.notes = append(r.notes, "read-only, so nothing can be written")
	}
	if m.doubt != "" {
		r.mark(trustEstimate, m.doubt)
	}
	switch {
	case remoteFS.Contains(m.fstype):
		r.mark(trustUnverified, "remote filesystem: the server reports these figures")
	case estimateFS.Contains(m.fstype):
		r.mark(trustEstimate, m.fstype+" reports an estimate of free space")
	}

	if raw, err := sys.readFile("/sys/dev/block/" + m.dev.String() + "/size"); err == nil {
		if sectors, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); err == nil && sectors*512 >= size {
			r.math = append(r.math,
				line{label: "device size", bytes: sectors * 512, note: m.source, both: true},
				line{op: "-", label: "filesystem structures", bytes: sectors*512 - size},
			)
		}
	}
	r.math = append(r.math,
		line{label: "filesystem size", bytes: size, note: "statfs blocks x fragment size"},
		line{op: "-", label: "root reserve or quota", bytes: reserve},
	)
	if m.readonly {
		r.math = append(r.math, line{op: "-", label: "free but read-only", bytes: unwritable})
	}
	freeNote := "bavail x fragment size"
	if m.readonly {
		freeNote = "read-only"
	}
	r.math = append(r.math,
		line{op: "=", label: "capacity", bytes: r.capacity(), both: true},
		line{label: "used", bytes: r.used, note: usedNote},
		line{label: "free", bytes: r.free, note: freeNote},
	)
	r.claims = dfClaims(sys, st)
	return r
}

// dfClaims gives the figures that the usual tool of the host shows for one filesystem.
func dfClaims(sys system, st fsStat) []line {
	tool := "df"
	if sys.host() == hostWindows {
		tool = "Explorer"
	}
	return []line{
		{label: tool + " Size", bytes: st.blocks * st.frsize, both: true},
		{label: tool + " Used", bytes: sub(st.blocks, st.bfree) * st.frsize},
		{label: tool + " Avail", bytes: st.bavail * st.frsize},
	}
}

// findBacking finds the filesystems that hold the backing files of a row.
// A loop device or a file vdev puts one piece of storage inside another.
func findBacking(sys system, r *row) {
	for _, p := range r.backing {
		var dev devID
		var err error
		base := path.Base(p)
		switch {
		case loopPath.MatchString(p):
			dev, err = sys.loopBacking(loopPath.FindStringSubmatch(p)[1])
		case strings.HasPrefix(p, "/dev/zvol/") || (strings.HasPrefix(base, "zd") && digits(base[2:]) > 0):
			r.mark(trustUnverified, p+" is a zvol, and the tool did not find the pool that holds it")
			continue
		case strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "/dev/"):
			var regular bool
			if dev, regular, err = sys.statFile(p); err == nil && !regular {
				continue
			}
		default:
			continue
		}
		if err != nil {
			r.mark(trustUnverified, fmt.Sprintf("cannot find what holds %s: %v", p, err))
			continue
		}
		r.hostDevs = append(r.hostDevs, dev)
	}
	if r.mount != "" && len(r.claims) > 0 && strings.HasPrefix(r.kind, "zfs") {
		dev, _, err := sys.statFile(r.mount)
		if err != nil || !slices.Contains(r.devs, dev) {
			return
		}
		if st, err := sys.statfs(r.mount); err == nil {
			r.claims = append(r.claims, dfClaims(sys, st)...)
		}
	}
}

// nest links each row to the row that holds its backing files, and caps its free space at the free space of that row.
func nest(rows []row, mounts []mount) {
	owner := map[devID]int{}
	for i, r := range rows {
		for _, d := range r.devs {
			owner[d] = i
		}
	}
	host := make([]int, len(rows))
	for i := range rows {
		host[i] = -1
		r := &rows[i]
		for _, d := range r.hostDevs {
			j, ok := owner[d]
			switch {
			case !ok:
				where := "device " + d.String()
				for _, m := range mounts {
					if m.dev == d {
						where = fmt.Sprintf("%s (%s)", m.point, m.fstype)
						break
					}
				}
				r.mark(trustUnverified, "its backing file is on "+where+", which is not in this report")
			case host[i] >= 0 && host[i] != j:
				r.mark(trustUnverified, "its backing files are on more than one filesystem")
			case j != i:
				host[i] = j
			}
		}
	}
	var settle func(i, depth int) uint64
	settle = func(i, depth int) uint64 {
		r := &rows[i]
		if host[i] < 0 || r.nested || depth > len(rows) {
			return r.free
		}
		h := &rows[host[i]]
		limit := settle(host[i], depth+1)
		r.nested, r.host = true, h.name
		note := "inside " + h.name + "; not added to the total"
		if h.unknown {
			r.mark(trustUnverified, "the free space of "+h.name+" is unknown, so the real limit is unknown too")
		} else if limit < r.free {
			r.free = limit
			note = "inside " + h.name + ", which limits its free space; not added to the total"
			r.math = append(r.math,
				line{label: "free, limited by " + h.name, bytes: r.free, note: "the host has less free space than this storage claims"},
				line{op: "=", label: "capacity with that limit", bytes: r.capacity()},
			)
		}
		// The free space here is only as sure as the limit it was compared with.
		if !h.unknown && h.trust > r.trust {
			r.mark(h.trust, "the figures of "+h.name+" are not exact")
		}
		r.notes = append([]string{note}, r.notes...)
		return r.free
	}
	for i := range rows {
		settle(i, 0)
	}
}

// order puts pools first, then filesystems by mount point, and each nested row under its host.
func order(rows []row) []row {
	sort.SliceStable(rows, func(i, j int) bool {
		zi, zj := strings.HasPrefix(rows[i].kind, "zfs"), strings.HasPrefix(rows[j].kind, "zfs")
		if zi != zj {
			return zi
		}
		if zi {
			return naturalLess(rows[i].name, rows[j].name)
		}
		return naturalLess(rows[i].mount, rows[j].mount)
	})
	var out []row
	var add func(r row, depth int)
	add = func(r row, depth int) {
		r.depth = depth
		out = append(out, r)
		for _, c := range rows {
			if c.nested && c.host == r.name && depth < len(rows) {
				add(c, depth+1)
			}
		}
	}
	for _, r := range rows {
		if !r.nested {
			add(r, 0)
		}
	}
	return out
}

// total adds every row that is not inside another row.
func total(rows []row) row {
	t := row{name: "TOTAL"}
	left, unknown := 0, 0
	for _, r := range rows {
		if r.nested {
			left++
			continue
		}
		if r.unknown {
			unknown++
		}
		t.used += r.used
		t.free += r.free
		if r.trust > t.trust {
			t.trust = r.trust
		}
	}
	if left > 0 {
		t.notes = append(t.notes, fmt.Sprintf("nested rows left out: %d", left))
	}
	if unknown > 0 {
		t.notes = append(t.notes, fmt.Sprintf("rows of unknown size left out: %d", unknown))
	}
	return t
}
