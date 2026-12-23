module github.com/wow-look-at-my/realdf

go 1.27.0

require (
	github.com/spf13/cobra v1.9.1
	github.com/wow-look-at-my/go-containers v0.0.0 // go-toolchain:branch=master
	github.com/stretchr/testify v1.10.0
	golang.org/x/sys v0.30.0
)

require (
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/spf13/pflag v1.0.6 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

godebug requires-go-toolchain=1 // upstream go cannot build this module: run go-toolchain
