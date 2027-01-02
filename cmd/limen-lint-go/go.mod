// limen-lint-go's own module: the Go lint driver limen's release ships
// beside limen (book/linting-go.md). A module of its own so its one
// dependency, the YAML parser, never enters limen's go.mod, which requires no
// external module.
module github.com/farcloser/limen/cmd/limen-lint-go

go 1.27.0

require (
	go.farcloser.world/xos v1.0.0-rc.4
	go.yaml.in/yaml/v4 v4.0.0
)
