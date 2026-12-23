// units.go holds unitMode.

package main

import (
	"fmt"
	"math"
	"strconv"
)

// unitMode selects how the tool prints a byte count.
type unitMode int

const (
	unitDecimal unitMode = iota // TB = 10^several bytes
	unitBinary                  // TiB = 2^many bytes
	unitBytes                   // the exact byte count
)

var (
	decimalNames = []string{"B", "kB", "MB", "GB", "TB", "PB", "EB"}
	binaryNames  = []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
)

// format prints n with significant digits and a unit that has its real name.
func (m unitMode) format(n uint64) string {
	base, names := 1000.0, decimalNames
	switch m {
	case unitBytes:
		return strconv.FormatUint(n, 10) + " B"
	case unitBinary:
		base, names = 1024.0, binaryNames
	}
	v, i := float64(n), 0
	for v >= base && i < len(names)-1 {
		v /= base
		i++
	}
	if i == 0 {
		return strconv.FormatUint(n, 10) + " B"
	}
	// A value that rounds up to the base moves to the next unit.
	if math.Round(v) >= base && i < len(names)-1 {
		v /= base
		i++
	}
	switch {
	case v >= 99.95:
		return fmt.Sprintf("%.0f %s", v, names[i])
	case v >= 9.995:
		return fmt.Sprintf("%.1f %s", v, names[i])
	}
	return fmt.Sprintf("%.2f %s", v, names[i])
}

// other gives the mode for the second figure on a line that shows unit systems.
func (m unitMode) other() unitMode {
	if m == unitBinary {
		return unitDecimal
	}
	return unitBinary
}

// formatPercent prints used as a percentage of capacity.
func formatPercent(used, capacity uint64) string {
	if capacity == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", float64(used)*100/float64(capacity))
}
