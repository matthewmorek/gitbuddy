package buildinfo

import _ "embed"

// Release builds override this default with the version from the tag.
var version = "dev"

//go:embed notices.txt
var Notices string

// Distribution is overridden by the release linker to enable self-update.
var Distribution = "source"

func Version() string { return version }
