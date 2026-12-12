package buildinfo

import (
	"testing"
)

// TestVersionIsTheReleaseNumber holds the one fact other packages depend on:
// the version is a constant in the source, so the changelog, the image tag and
// the API all report the same string.
func TestVersionIsTheReleaseNumber(t *testing.T) {
	if Version != "5.0.0" {
		t.Errorf("Version = %q; the changelog's top section and the image tag have to agree with it", Version)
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
