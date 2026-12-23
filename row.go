// row.go holds trust.

package main

import "math/bits"

// trust says how far the tool can stand behind a row.
type trust int

const (
	trustExact      trust = iota // physical truth, computed from measured inputs
	trustEstimate                // close, but one input is not exact
	trustUnverified              // the figures are what the storage claims
)

func (t trust) String() string {
	switch t {
	case trustExact:
		return "exact"
	case trustEstimate:
		return "estimate"
	}
	return "UNVERIFIED"
}

// line is one step of the arithmetic that --explain prints.
type line struct {
	op    string // "-", "=" or empty
	label string
	bytes uint64
	note  string
	both  bool // print the figure in both unit systems
}

// row is one piece of storage in the report.
type row struct {
	name  string
	kind  string
	mount string
	used  uint64
	free  uint64
	trust trust
	notes []string
	// unknown marks a row with no figures at all. A zero there is not a measurement.
	unknown bool

	devs     []devID  // device numbers of the mounts that belong to this row
	backing  []string // device or file paths that this row.
	hostDevs []devID  // filesystems that hold the backing files of this row
	host     string   // name of the row that holds this row, when the tool found it
	nested   bool     // the host is in the report, so the total leaves this row out
	depth    int      // nesting level in the printed table

	math   []line
	claims []line
}

func (r *row) capacity() uint64 { return r.used + r.free }

// mark lowers the trust of the row and records the reason.
func (r *row) mark(t trust, note string) {
	if t > r.trust {
		r.trust = t
	}
	r.notes = append(r.notes, note)
}

// markUnknown records that the tool has no figures for the row.
func (r *row) markUnknown(note string) {
	r.unknown = true
	r.mark(trustUnverified, note)
}

// mulDiv returns a*num/den without overflow in the product.
func mulDiv(a, num, den uint64) uint64 {
	hi, lo := bits.Mul64(a, num)
	if den == 0 || hi >= den {
		return ^uint64(0)
	}
	q, _ := bits.Div64(hi, lo, den)
	return q
}

func sub(a, b uint64) uint64 {
	if b > a {
		return 0
	}
	return a - b
}
