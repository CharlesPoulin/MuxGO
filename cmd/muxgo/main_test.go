package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestDeriveSessionName(t *testing.T) {
	name := deriveSessionName("/tmp/My Repo")
	if !strings.HasPrefix(name, "my-repo-") {
		t.Fatalf("unexpected session name %q", name)
	}
}

func TestBuildLazygitConfigIncludesHelpers(t *testing.T) {
	config := buildLazygitConfig("/tmp/muxgo-helper", "/repo", "/state")
	if !strings.Contains(config, "internal-edit") {
		t.Fatalf("expected helper command in config: %s", config)
	}
	if !strings.Contains(config, "editAtLineAndWait") {
		t.Fatalf("expected editAtLineAndWait in config: %s", config)
	}
}

func TestResolveTargetFile(t *testing.T) {
	got, err := resolveTargetFile("/repo", "dir/file.txt")
	if err != nil {
		t.Fatalf("resolveTargetFile returned error: %v", err)
	}
	if got != "/repo/dir/file.txt" {
		t.Fatalf("unexpected resolved path %q", got)
	}
}

func TestBuildCodeArgsOpensRepoAndFocusesFile(t *testing.T) {
	got := buildCodeArgs("/repo", "/repo/dir/file.txt", 14)
	want := []string{
		"--reuse-window",
		"--wait",
		"/repo",
		"--goto",
		"/repo/dir/file.txt:14:1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected code args: got %v want %v", got, want)
	}
}
