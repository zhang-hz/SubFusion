package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestStringContainsBuildIdentity(t *testing.T) {
	oldVersion, oldCommit, oldBuildTime := Version, Commit, BuildTime
	t.Cleanup(func() { Version, Commit, BuildTime = oldVersion, oldCommit, oldBuildTime })

	Version = "1.2.3"
	Commit = "abc123"
	BuildTime = "2026-01-02T03:04:05Z"

	got := String()
	for _, want := range []string{"subfusion 1.2.3", "abc123", "2026-01-02T03:04:05Z", runtime.Version(), runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(got, want) {
			t.Errorf("String() = %q, missing %q", got, want)
		}
	}
}

func TestDefaultsAreSet(t *testing.T) {
	if Version == "" || Commit == "" || BuildTime == "" {
		t.Fatalf("build identity defaults must be non-empty: %q %q %q", Version, Commit, BuildTime)
	}
}
