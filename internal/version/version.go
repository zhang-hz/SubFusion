// Package version exposes the build identity injected at link time.
package version

import (
	"fmt"
	"runtime"
)

// Injected with -ldflags "-X subfusion/internal/version.Version=...".
var (
	// Version is the SubFusion release version ("dev" for local builds).
	Version = "dev"
	// Commit is the source revision the binary was built from.
	Commit = "unknown"
	// BuildTime is the UTC RFC 3339 build timestamp.
	BuildTime = "unknown"
)

// String renders the full build identity. It intentionally contains no
// configuration, paths or credentials.
func String() string {
	return fmt.Sprintf("subfusion %s (commit %s, built %s, %s %s/%s)",
		Version, Commit, BuildTime, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
