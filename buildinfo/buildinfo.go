// Package buildinfo is the build stamp every Serendip binary carries (spec
// 033 plan decision 14). A preview release sets it with the linker:
//
//	-ldflags "-X github.com/serendip-infra/serendip-infra/buildinfo.stamp=preview-20261223-8ebbaf1"
//
// A build without the flag is "dev", with the commit Go recorded, if any.
// It imports nothing of Serendip's, so any package may use it.
package buildinfo

import (
	"regexp"
	"runtime/debug"
)

// stamp is set by -ldflags -X. It stays a string variable: -X can't set
// a constant.
var stamp string

// stampPattern is what release-preview.sh stamps. Anything else (a hand
// build's -X typo) reads as dev, so a binary never claims a release it
// isn't.
var stampPattern = regexp.MustCompile(`^preview-[0-9]{8}-[0-9a-f]{7}(-dirty)?$`)

// Version is the build's stamp: "preview-YYYYMMDD-<sha7>" from a release,
// or "dev", "dev-<sha7>" or "dev-<sha7>-dirty" from any other build.
func Version() string {
	if stampPattern.MatchString(stamp) {
		return stamp
	}
	return devVersion(debug.ReadBuildInfo)
}

// Release says the build came from release-preview.sh.
func Release() bool { return stampPattern.MatchString(stamp) }

func devVersion(read func() (*debug.BuildInfo, bool)) string {
	info, ok := read()
	if !ok {
		return "dev"
	}
	var rev string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) < 7 {
		return "dev"
	}
	v := "dev-" + rev[:7]
	if dirty {
		v += "-dirty"
	}
	return v
}
