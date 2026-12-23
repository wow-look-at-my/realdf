package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"
)

var errIncomplete = errors.New("the report is incomplete")

func newRootCmd(sys system, stdout, stderr io.Writer) *cobra.Command {
	var binary, bytes, explain bool
	cmd := &cobra.Command{
		Use:   "realdf",
		Short: "Show how big each piece of storage really is",
		Long: `realdf reports the true capacity, the space physically used and the space
actually free for each pool and filesystem on the machine.

If realdf says a volume holds X, it is possible to write X bytes of random
data to it. Parity, internal reserves and dedup savings are not capacity.

The CHECK column says how far each row can be trusted:
  exact       computed from measured physical inputs
  estimate    close, but one input is not exact; NOTES says which
  UNVERIFIED  the figures are what the storage claims, or unknown; NOTES says why

TB is 10^12 bytes. TiB is 2^40 bytes.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(*cobra.Command, []string) error {
			units := unitDecimal
			switch {
			case bytes:
				units = unitBytes
			case binary:
				units = unitBinary
			}
			rep, err := collect(sys, units)
			if err != nil {
				return err
			}
			printTable(stdout, rep, units)
			if explain {
				printExplain(stdout, rep, units)
			}
			for _, p := range rep.problems {
				fmt.Fprintln(stderr, "realdf: "+p)
			}
			if len(rep.problems) > 0 {
				return errIncomplete
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&binary, "binary", "i", false, "print binary units (TiB = 2^40 bytes)")
	cmd.Flags().BoolVarP(&bytes, "bytes", "b", false, "print exact byte counts")
	cmd.Flags().BoolVarP(&explain, "explain", "x", false, "show the arithmetic for each row and what zpool, zfs and df claim")
	cmd.MarkFlagsMutuallyExclusive("binary", "bytes")
	return cmd
}

func main() {
	if err := newRootCmd(realSystem{}, os.Stdout, os.Stderr).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "realdf: "+err.Error())
		os.Exit(1)
	}
}
