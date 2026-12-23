module github.com/wow-look-at-my/realdf

require (
	github.com/spf13/cobra v1.9.1
	github.com/stretchr/testify v1.10.0
	golang.org/x/sys v0.30.0
)

godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain
