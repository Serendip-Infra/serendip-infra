package buildinfo

import (
	"runtime/debug"
	"testing"
)

func TestVersion(t *testing.T) {
	defer func(s string) { stamp = s }(stamp)
	for _, tc := range []struct {
		stamp   string
		release bool
	}{
		{"preview-20261223-8ebbaf1", true},
		{"preview-20261223-8ebbaf1-dirty", true},
		{"", false},
		{"preview-2026-8ebbaf1", false},
		{"v1.0.0", false},
		{"preview-20261223-8ebbaf1\n", false},
	} {
		stamp = tc.stamp
		if got := Release(); got != tc.release {
			t.Errorf("stamp %q: Release() = %v", tc.stamp, got)
		}
		v := Version()
		if tc.release && v != tc.stamp {
			t.Errorf("stamp %q: Version() = %q", tc.stamp, v)
		}
		if !tc.release && v == tc.stamp {
			t.Errorf("stamp %q: Version() kept the bad stamp", tc.stamp)
		}
	}
}

func TestDevVersion(t *testing.T) {
	info := func(settings ...debug.BuildSetting) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) { return &debug.BuildInfo{Settings: settings}, true }
	}
	for _, tc := range []struct {
		name string
		read func() (*debug.BuildInfo, bool)
		want string
	}{
		{"no info", func() (*debug.BuildInfo, bool) { return nil, false }, "dev"},
		{"no vcs", info(), "dev"},
		{"clean", info(debug.BuildSetting{Key: "vcs.revision", Value: "8ebbaf1c0ffee"}, debug.BuildSetting{Key: "vcs.modified", Value: "false"}), "dev-8ebbaf1"},
		{"dirty", info(debug.BuildSetting{Key: "vcs.revision", Value: "8ebbaf1c0ffee"}, debug.BuildSetting{Key: "vcs.modified", Value: "true"}), "dev-8ebbaf1-dirty"},
		{"short rev", info(debug.BuildSetting{Key: "vcs.revision", Value: "8eb"}), "dev"},
	} {
		if got := devVersion(tc.read); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
