// Package interfacediff holds the two snapshots of a made-up extruder that
// "trailsource diff --example" compares, so that the first comparison needs
// neither a server nor a copy of this repository.
package interfacediff

import _ "embed"

// Before and After are the snapshots before and after a controller update.
var (
	//go:embed before.json
	Before []byte
	//go:embed after.json
	After []byte
)
