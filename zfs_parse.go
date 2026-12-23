// zfs_parse.go holds vdev.

package main

import (
	"fmt"

	"github.com/wow-look-at-my/go-containers/set"
	"regexp"
	"strconv"
	"strings"
)

type leaf struct {
	path string
	size uint64
}

// vdev is one top-level vdev that holds pool data.
type vdev struct {
	name   string
	class  string // empty, "special" or "dedup"
	size   uint64
	alloc  uint64
	free   uint64
	leaves []leaf
	odd    string // a child row that is not a plain device
}

type pool struct {
	name   string
	size   uint64
	alloc  uint64
	free   uint64
	vdevs  []vdev
	hasLog bool
	down   bool // zpool prints "-" for every figure of a pool that is not available
}

type dataset struct{ used, avail uint64 }

type poolProps struct {
	ashift    uint64
	expansion string
}

// zpool prints these class headers with spaces, never with tabs.
var vdevClasses = set.Of("dedup", "special", "logs", "cache", "spare")

// parseZpoolList reads `zpool list -HpvP`. With -H every vdev row starts with one tab, so the
// columns give the tree. A row with a numeric ALLOC is a top-level vdev, a row with "-" is a
// member of the vdev above it.
func parseZpoolList(out string) ([]pool, error) {
	var pools []pool
	class := ""
	for _, raw := range strings.Split(out, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if !strings.HasPrefix(raw, "\t") {
			f := strings.Split(raw, "\t")
			if len(f) < 4 {
				name := strings.Fields(raw)[0]
				if !vdevClasses.Contains(name) || len(pools) == 0 {
					return nil, fmt.Errorf("zpool list: cannot read line %q", raw)
				}
				class = name
				continue
			}
			if f[1] == "-" {
				pools = append(pools, pool{name: f[0], down: true})
				class = ""
				continue
			}
			nums, err := parseUints(f[1:4])
			if err != nil {
				return nil, fmt.Errorf("zpool list: pool %q: %w", f[0], err)
			}
			pools = append(pools, pool{name: f[0], size: nums[0], alloc: nums[1], free: nums[2]})
			class = ""
			continue
		}
		f := strings.Split(raw[1:], "\t")
		if len(f) < 4 || len(pools) == 0 {
			return nil, fmt.Errorf("zpool list: cannot read line %q", raw)
		}
		p := &pools[len(pools)-1]
		if p.down {
			continue
		}
		if class == "logs" || class == "cache" || class == "spare" {
			p.hasLog = p.hasLog || class == "logs"
			continue
		}
		size, _ := strconv.ParseUint(f[1], 10, 64)
		if f[2] != "-" {
			nums, err := parseUints(f[1:4])
			if err != nil {
				return nil, fmt.Errorf("zpool list: vdev %q: %w", f[0], err)
			}
			p.vdevs = append(p.vdevs, vdev{name: f[0], class: class, size: nums[0], alloc: nums[1], free: nums[2]})
			continue
		}
		if len(p.vdevs) == 0 {
			return nil, fmt.Errorf("zpool list: member %q has no vdev above it", f[0])
		}
		v := &p.vdevs[len(p.vdevs)-1]
		if !strings.HasPrefix(f[0], "/") {
			v.odd = f[0]
		}
		v.leaves = append(v.leaves, leaf{path: f[0], size: size})
	}
	for i := range pools {
		for j := range pools[i].vdevs {
			v := &pools[i].vdevs[j]
			if len(v.leaves) == 0 {
				v.leaves = []leaf{{path: v.name, size: v.size}}
			}
		}
	}
	return pools, nil
}

func parseUints(f []string) ([]uint64, error) {
	out := make([]uint64, len(f))
	for i, s := range f {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a byte count", s)
		}
		out[i] = n
	}
	return out, nil
}

// parseZfsList reads `zfs list -Hp -d 0 -o name,used,available`.
func parseZfsList(out string) (map[string]dataset, error) {
	sets := map[string]dataset{}
	for _, raw := range strings.Split(out, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		f := strings.Split(raw, "\t")
		if len(f) != 3 {
			return nil, fmt.Errorf("zfs list: cannot read line %q", raw)
		}
		nums, err := parseUints(f[1:])
		if err != nil {
			return nil, fmt.Errorf("zfs list: dataset %q: %w", f[0], err)
		}
		sets[f[0]] = dataset{used: nums[0], avail: nums[1]}
	}
	return sets, nil
}

// parseZpoolGet reads `zpool get -Hp -o name,property,value ashift,feature@raidz_expansion`.
func parseZpoolGet(out string) map[string]poolProps {
	props := map[string]poolProps{}
	for _, raw := range strings.Split(out, "\n") {
		f := strings.Split(raw, "\t")
		if len(f) != 3 {
			continue
		}
		p := props[f[0]]
		switch f[1] {
		case "ashift":
			p.ashift, _ = strconv.ParseUint(f[2], 10, 64)
		case "feature@raidz_expansion":
			p.expansion = f[2]
		}
		props[f[0]] = p
	}
	return props
}

var (
	raidzName  = regexp.MustCompile(`^raidz([123])-\d+$`)
	mirrorName = regexp.MustCompile(`^mirror-\d+$`)
)
