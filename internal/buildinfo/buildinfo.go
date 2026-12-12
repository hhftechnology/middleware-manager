// Package buildinfo holds what this binary knows about itself.
//
// It exists so that the HTTP layer, which reports the version, and the
// database layer, which names a pre-migration backup after it, can agree on
// one string without either importing the other.
package buildinfo

import (
	"runtime/debug"
	"sync"
)

// Version is the release this binary belongs to.
//
// It is a plain constant rather than something stamped at build time, because
// the release number is a fact about the source: the changelog, the image tag
// and this string have to agree, and a value injected by whoever ran the build
// can disagree with the tree it was built from. Commit and BuildTime are the
// opposite case.
const Version = "5.0.0"

// Commit and BuildTime are stamped with -ldflags -X by the Makefile, the
// Dockerfile and CI. Left empty, they are read from the build's own VCS
// stamps, which Go records for a build made inside a repository. A build with
// neither reports "unknown" rather than guessing.
var (
	Commit    = ""
	BuildTime = ""
)

var readStamps sync.Once

// stamps fills in Commit and BuildTime from the build's VCS information when
// the linker did not provide them. A container build has no repository to read
// (the image context excludes .git), which is why the flags exist as well.
func stamps() {
	readStamps.Do(func() {
		if Commit != "" && BuildTime != "" {
			return
		}
		if info, ok := debug.ReadBuildInfo(); ok {
			Commit, BuildTime = fromSettings(Commit, BuildTime, info.Settings)
		}
	})
}

// fromSettings fills whichever of commit and built the linker left empty
// from the VCS settings Go recorded. A value the linker set always wins.
func fromSettings(commit, built string, settings []debug.BuildSetting) (string, string) {
	for _, setting := range settings {
		switch setting.Key {
		case "vcs.revision":
			if commit == "" {
				commit = setting.Value
			}
		case "vcs.time":
			if built == "" {
				built = setting.Value
			}
		}
	}
	return commit, built
}

// Revision returns the commit this binary was built from, or "unknown".
func Revision() string {
	stamps()
	return orUnknown(Commit)
}

// Built returns when this binary was built, or "unknown".
func Built() string {
	stamps()
	return orUnknown(BuildTime)
}

func orUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
