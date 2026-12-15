package forgediff

import (
	"reflect"
	"testing"
)

func TestHunksPreserveLines(t *testing.T) {
	patch := "@@ -4,2 +4,2 @@ function\n \n--- old\n\\ No newline at end of file\n+++ new\n\\ No newline at end of file\n" +
		"@@ -10,0 +11 @@\n+another line"
	want := []Hunk{
		{OldStart: 4, NewStart: 4, Lines: []Line{{"context", ""}, {"removed", "-- old"}, {"added", "++ new"}}},
		{OldStart: 10, NewStart: 11, Lines: []Line{{"added", "another line"}}},
	}
	if got := Hunks(patch); !reflect.DeepEqual(got, want) {
		t.Fatalf("hunks = %#v, want %#v", got, want)
	}
}

func TestParseKeepsCompleteFilesBeforeError(t *testing.T) {
	diff := "diff --git a/removed.txt b/removed.txt\ndeleted file mode 100644\n--- a/removed.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-gone\n" +
		"diff --git a/image b/image\nBinary files a/image and b/image differ\n" +
		"diff --git a/script b/script\nold mode 100644\nnew mode 100755\n" +
		"diff --git a/truncated b/truncated\n--- a/truncated\n+++ b/truncated\n@@ -1 +1 @@\n-old\n"
	files, err := Parse(diff)
	if err == nil || len(files) != 3 {
		t.Fatalf("Parse returned %d files and error %v", len(files), err)
	}
	removed, binary, mode := files[0], files[1], files[2]
	if removed.Path != "removed.txt" || removed.Change != "removed" || removed.Lines != 1 || removed.Deletions != 1 || removed.Hunks[0].NewStart != 0 {
		t.Errorf("removed file = %#v", removed)
	}
	if binary.Path != "image" || !binary.Binary || len(binary.Hunks) != 0 {
		t.Errorf("binary file = %#v", binary)
	}
	if mode.Path != "script" || mode.Change != "modified" || mode.Hunks == nil || len(mode.Hunks) != 0 {
		t.Errorf("mode-only file = %#v", mode)
	}
}
