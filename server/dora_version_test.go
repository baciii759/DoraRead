package main

import "testing"

func TestDoraAgentVersionIsReadable(t *testing.T) {
	previousVersion, previousCommit := appVersion, buildCommit
	defer func() {
		appVersion, buildCommit = previousVersion, previousCommit
	}()
	cases := []struct {
		version string
		commit  string
		want    string
	}{
		{"2.5.0+96.1.cfa20d5", "cfa20d5e56a0bcf3724dea8349d942e2f8551838", "2.5.0-96.1.cfa20d5"},
		{"2.5.0-rc.1", "dev", "2.5.0-rc.1"},
		{"dev", "cfa20d5e56a0bcf3724dea8349d942e2f8551838", "dev-cfa20d5"},
		{"", "", "dev"},
	}
	for _, item := range cases {
		appVersion, buildCommit = item.version, item.commit
		if got := doraAgentVersion(); got != item.want {
			t.Fatalf("doraAgentVersion(%q, %q) = %q, want %q", item.version, item.commit, got, item.want)
		}
	}
}
