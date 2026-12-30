package buildinfo

import (
	"os"
	"regexp"
	"runtime/debug"
	"testing"
)

// TestVersionIsTheReleaseNumber holds the one fact other packages depend on:
// the version is a constant in the source, so the changelog, the image tag and
// the API all report the same string. The changelog's top release is the
// version a local build reports.
func TestVersionIsTheReleaseNumber(t *testing.T) {
	changelog, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatalf("read the changelog: %v", err)
	}
	top := regexp.MustCompile(`(?m)^## \[([0-9]+\.[0-9]+\.[0-9]+)\]`).FindSubmatch(changelog)
	if top == nil {
		t.Fatal("the changelog has no release heading")
	}
	if Version != string(top[1]) {
		t.Errorf("Version = %q, but the changelog's top release is %s; the two have to agree", Version, top[1])
	}
}

// TestRevisionAndBuiltAreAlwaysReportable holds that an unstamped build says
// so rather than answering with an empty field a client has to interpret.
func TestRevisionAndBuiltAreAlwaysReportable(t *testing.T) {
	if got := Revision(); got == "" {
		t.Error("Revision() is empty; an unstamped build should report \"unknown\" or the commit Go recorded")
	}
	if got := Built(); got == "" {
		t.Error("Built() is empty; an unstamped build should report \"unknown\" or the time Go recorded")
	}
	t.Logf("version=%s revision=%s built=%s", Version, Revision(), Built())
}

// TestOrUnknown covers the substitution on its own, which is the part a build
// without VCS information relies on.
func TestOrUnknown(t *testing.T) {
	if got := orUnknown(""); got != "unknown" {
		t.Errorf("orUnknown(\"\") = %q, want \"unknown\"", got)
	}
	if got := orUnknown("abc1234"); got != "abc1234" {
		t.Errorf("orUnknown(%q) = %q, want it unchanged", "abc1234", got)
	}
}

func TestFromSettings(t *testing.T) {
	recorded := []debug.BuildSetting{
		{Key: "GOARCH", Value: "amd64"},
		{Key: "vcs.revision", Value: "abc1234"},
		{Key: "vcs.time", Value: "2026-12-11T10:00:00Z"},
	}
	cases := []struct {
		name                  string
		commit, built         string
		settings              []debug.BuildSetting
		wantCommit, wantBuilt string
	}{
		{"nothing stamped takes what Go recorded", "", "", recorded, "abc1234", "2026-12-11T10:00:00Z"},
		{"a stamped commit wins", "linker", "", recorded, "linker", "2026-12-11T10:00:00Z"},
		{"a stamped time wins", "", "linker-time", recorded, "abc1234", "linker-time"},
		{"nothing recorded leaves both empty", "", "", nil, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			commit, built := fromSettings(tc.commit, tc.built, tc.settings)
			if commit != tc.wantCommit || built != tc.wantBuilt {
				t.Errorf("fromSettings = (%q, %q), want (%q, %q)", commit, built, tc.wantCommit, tc.wantBuilt)
			}
		})
	}
}
