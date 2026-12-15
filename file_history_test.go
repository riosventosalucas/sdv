package main

import (
	"strings"
	"testing"
)

func TestDirectoryHistory(t *testing.T) {
	r := Repository{Path: "src", Files: []Entry{{Name: "lib", Folder: true}, {Name: "main.go"}, {Name: "old"}, {Name: "untouched"}}}
	r.readHistory(strings.NewReader("\x00abcdef1 2026-01-03 Fix library\x00\nsrc/lib/file.go\x00src/main.go\x00\x00abcdef2 2026-01-02 Prior\x00\nsrc/lib/a.go\x00other/old\x00src/old\x00src/untouched"))
	if len(r.Last) != 3 || r.Last["lib"].Message != "Fix library" || r.Last["main.go"].Hash != "abcdef1" || r.Last["old"].Date != "2026-01-02" {
		t.Fatalf("unexpected last changes: %+v", r.Last)
	}
}
