// zfs_math.go holds vdevMath.

package main

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	zfsRecord   = 131072 // the block size that ZFS uses to compute its deflate ratio
	slopShift   = 5
	slopMax     = 128 << 30 // spa_max_slop
	slopMin     = 128 << 20 // spa_min_slop
	ashiftGuess = 12
)

// vdevMath is the space arithmetic of one top-level vdev. d/t is the exact share of allocated bytes that is data.
type vdevMath struct{ d, t, deflate uint64 }

func raidzMath(parity, width, ashift uint64) vdevMath {
	d := uint64(zfsRecord) >> ashift
	t := d + parity*((d+width-parity-1)/(width-parity))
	if rem := t % (parity + 1); rem != 0 {
		t += parity + 1 - rem
	}
	return vdevMath{d: d, t: t, deflate: zfsRecord / ((t << ashift) >> 9)}
}

var plainMath = vdevMath{d: 1, t: 1, deflate: 512}

// describe returns the arithmetic of a vdev, a short name for it, and a problem when the tool cannot verify it.
func (v vdev) describe(ashift uint64) (m vdevMath, desc string, t trust, problem string) {
	width := uint64(len(v.leaves))
	switch {
	case v.odd != "":
		return plainMath, v.name, trustUnverified, fmt.Sprintf("vdev %s has member %s, which the tool does not handle", v.name, v.odd)
	case mirrorName.MatchString(v.name):
		return plainMath, fmt.Sprintf("mirror (%d way)", width), trustExact, ""
	case raidzName.MatchString(v.name):
		parity, _ := strconv.ParseUint(raidzName.FindStringSubmatch(v.name)[1], 10, 64)
		desc = fmt.Sprintf("raidz%d (%d wide)", parity, width)
		if width <= parity {
			return plainMath, desc, trustUnverified, fmt.Sprintf("vdev %s shows %d members, too few for its parity", v.name, width)
		}
		if ashift == 0 {
			return raidzMath(parity, width, ashiftGuess), desc, trustEstimate, "the pool does not record its ashift, so the tool assumed 12"
		}
		if ashift < 9 || ashift > 16 {
			return plainMath, desc, trustUnverified, fmt.Sprintf("ashift %d is outside the range the tool handles", ashift)
		}
		return raidzMath(parity, width, ashift), desc, trustExact, ""
	case width == 1 && v.leaves[0].path == v.name && strings.HasPrefix(v.name, "/"):
		return plainMath, "single disk", trustExact, ""
	}
	return plainMath, v.name, trustUnverified, fmt.Sprintf("vdev layout %s is not handled", v.name)
}

// expectedSlop follows spa_get_slop_space, before the embedded log reduces it.
func expectedSlop(dspace uint64) uint64 {
	slop := min(dspace>>slopShift, uint64(slopMax))
	return max(slop, min(dspace>>1, uint64(slopMin)))
}

// poolRow turns the ZFS inputs for one pool into a report row.
func poolRow(p pool, ds *dataset, props poolProps, units unitMode) row {
	r := row{name: p.name}
	var installed, overhead, redundancy, gross, dspace, dalloc, freeRaw uint64
	var weighted float64
	var first vdevMath
	same := true
	var kinds []string
	devices := 0

	for i, v := range p.vdevs {
		m, desc, t, problem := v.describe(props.ashift)
		if problem != "" {
			r.mark(t, problem)
		}
		if v.class != "" {
			desc = v.class + " " + desc
			r.mark(trustEstimate, fmt.Sprintf("the %s vdev holds only metadata or small blocks, but its space is in these figures", v.class))
		}
		if len(kinds) == 0 || kinds[len(kinds)-1] != desc {
			kinds = append(kinds, desc)
		}
		if i == 0 {
			first = m
		}
		if m.d*first.t*first.deflate != first.d*m.t*m.deflate {
			same = false
		}

		space := v.alloc + v.free
		var sum, smallest uint64
		for _, l := range v.leaves {
			sum += l.size
			if smallest == 0 || l.size < smallest {
				smallest = l.size
			}
		}
		devices += len(v.leaves)
		installed += sum
		data := mulDiv(space, m.d, m.t)
		if mirrorName.MatchString(v.name) {
			redundancy += sum - smallest
			overhead += sub(smallest, space)
		} else {
			redundancy += space - data
			overhead += sub(sum, space)
		}
		gross += data
		r.used += mulDiv(v.alloc, m.d, m.t)
		dspace += (space >> 9) * m.deflate
		dalloc += (v.alloc >> 9) * m.deflate
		freeRaw += v.free
		weighted += float64(v.free) * float64(m.d*512) / float64(m.t*m.deflate)
	}
	r.kind = strings.TrimSpace("zfs " + strings.Join(kinds, " + "))
	if p.down {
		r.markUnknown("the pool is not available, so its size is unknown")
		return r
	}
	if len(p.vdevs) == 0 {
		r.markUnknown("zpool list shows no data vdevs for this pool")
		return r
	}

	if props.expansion == "active" {
		r.mark(trustEstimate, "a raidz expansion ran on this pool, and old blocks keep the old parity ratio")
	}

	freeNote := ""
	switch {
	case ds == nil:
		for _, v := range p.vdevs {
			m, _, _, _ := v.describe(props.ashift)
			r.free += mulDiv(v.free, m.d, m.t)
		}
		freeNote = "pool FREE x data fraction"
		r.mark(trustUnverified, "zfs list gave no root dataset, so FREE still includes the reserve that ZFS holds back")
	case same:
		r.free = mulDiv(ds.avail, first.d*512, first.t*first.deflate)
		freeNote = fmt.Sprintf("zfs AVAIL %s x (%d/%d) / (%d/512)", units.format(ds.avail), first.d, first.t, first.deflate)
	default:
		r.free = uint64(float64(ds.avail) * weighted / float64(max(freeRaw, 1)))
		freeNote = "zfs AVAIL x data fraction, weighted by the free space of each vdev"
		r.mark(trustEstimate, "the vdevs have different data fractions, so FREE depends on where ZFS writes")
	}

	if ds != nil && r.trust != trustUnverified {
		held := int64(dspace) - int64(dalloc) - int64(ds.avail)
		want := int64(expectedSlop(dspace))
		if held < want*7/10 || held > want*115/100 {
			shown := "a negative amount"
			if held >= 0 {
				shown = units.format(uint64(held))
			}
			r.mark(trustEstimate, fmt.Sprintf("ZFS holds back %s where about %s is normal (reservation, quota or checkpoint)", shown, units.format(uint64(want))))
		}
	}

	usedNote := "zpool ALLOC x data fraction"
	if same && len(p.vdevs) > 0 {
		usedNote = fmt.Sprintf("zpool ALLOC %s x %d/%d", units.format(p.alloc), first.d, first.t)
	}
	r.math = []line{
		{label: "drives installed", bytes: installed, note: fmt.Sprintf("%d devices", devices), both: true},
		{op: "-", label: "labels, alignment, size mismatch", bytes: overhead},
		{op: "-", label: "redundancy", bytes: redundancy, note: strings.Join(kinds, " + ")},
		{op: "-", label: "held back by ZFS", bytes: sub(gross, r.capacity()), note: "slop space and reservations"},
		{op: "=", label: "capacity", bytes: r.capacity(), both: true},
		{label: "used", bytes: r.used, note: usedNote},
		{label: "free", bytes: r.free, note: freeNote},
	}
	r.claims = []line{
		{label: "zpool list SIZE", bytes: p.size, note: "includes parity and the reserve", both: true},
		{label: "zpool list ALLOC", bytes: p.alloc, note: "includes parity"},
		{label: "zpool list FREE", bytes: p.free, note: "includes parity and the reserve"},
	}
	if ds != nil {
		r.claims = append(r.claims,
			line{label: "zfs list USED", bytes: ds.used, note: "counts a shared block once per reference"},
			line{label: "zfs list AVAIL", bytes: ds.avail, note: "uses the rounded deflate ratio"},
		)
		if ds.used > dalloc && (ds.used-dalloc)*1000 > dspace {
			r.math = append(r.math, line{label: "counted twice by zfs USED", bytes: ds.used - dalloc, note: "dedup or clones; these bytes are not on disk"})
		}
	}
	if p.hasLog {
		r.notes = append(r.notes, "log devices are not capacity and are left out")
	}
	return r
}
