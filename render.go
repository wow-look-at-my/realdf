// render.go holds printTable.

package main

import (
	"fmt"
	"io"
	"strings"
)

// printTable writes one line per row, then the total.
func printTable(w io.Writer, rep report, units unitMode) {
	header := []string{"STORAGE", "CAPACITY", "USED", "FREE", "USED%", "CHECK", "MOUNT", "NOTES"}
	table := [][]string{header}
	for _, r := range append(append([]row{}, rep.rows...), rep.total) {
		mount := r.mount
		if mount == "" {
			mount = "-"
		}
		capacity, used, free := units.format(r.capacity()), units.format(r.used), units.format(r.free)
		if r.unknown {
			capacity, used, free = "unknown", "unknown", "unknown"
		}
		table = append(table, []string{
			strings.Repeat("  ", r.depth) + r.name,
			capacity,
			used,
			free,
			formatPercent(r.used, r.capacity()),
			r.trust.String(),
			mount,
			strings.Join(r.notes, "; "),
		})
	}
	width := make([]int, len(header))
	for _, cells := range table {
		for i, c := range cells {
			width[i] = max(width[i], len(c))
		}
	}
	for n, cells := range table {
		if n == len(table)-1 {
			fmt.Fprintln(w)
		}
		var b strings.Builder
		for i, c := range cells {
			switch {
			case i == len(cells)-1:
				b.WriteString(c)
			case i >= 1 && i <= 4:
				fmt.Fprintf(&b, "%*s  ", width[i], c)
			default:
				fmt.Fprintf(&b, "%-*s  ", width[i], c)
			}
		}
		fmt.Fprintln(w, strings.TrimRight(b.String(), " "))
	}
}

// printExplain writes the arithmetic of each row beside what the standard tools claim.
func printExplain(w io.Writer, rep report, units unitMode) {
	for _, r := range rep.rows {
		fmt.Fprintf(w, "\n%s: %s, %s\n", r.name, r.kind, r.trust)
		for _, n := range r.notes {
			fmt.Fprintf(w, "  note: %s\n", n)
		}
		printLines(w, r.math, units)
		if len(r.claims) > 0 {
			fmt.Fprintln(w, "  what other tools claim:")
			printLines(w, r.claims, units)
		}
	}
}

func printLines(w io.Writer, lines []line, units unitMode) {
	labelWidth, valueWidth := 0, 0
	values := make([]string, len(lines))
	for i, l := range lines {
		values[i] = units.format(l.bytes)
		labelWidth = max(labelWidth, len(l.label))
		valueWidth = max(valueWidth, len(values[i]))
	}
	for i, l := range lines {
		op := l.op
		if op == "" {
			op = " "
		}
		note := l.note
		if l.both && units != unitBytes {
			note = strings.TrimSpace("(" + units.other().format(l.bytes) + ") " + note)
		}
		fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %s %-*s  %*s  %s", op, labelWidth, l.label, valueWidth, values[i], note), " "))
	}
}
