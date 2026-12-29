package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestStoreExecutable(t *testing.T) {
	// Use an isolated directory as the store. No actual package or profile
	// is modified by this test.
	base := t.TempDir()
	store := filepath.Join(base, "store")
	pkg := filepath.Join(store, strings.Repeat("a", 32)+"-agent")
	lib := filepath.Join(store, strings.Repeat("b", 32)+"-lib")
	bin := filepath.Join(pkg, "bin")
	for _, dir := range []string{bin, pkg + "/libexec", lib + "/bin", store + "-other", store + "/.links"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{bin + "/direct", pkg + "/libexec/agent", lib + "/bin/agent", store + "/.links/agent"} {
		if err := os.WriteFile(file, []byte("test"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(bin+"/data", nil, 0600); err != nil {
		t.Fatal(err)
	}
	symlink := func(at, target string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	symlink(bin+"/relative", "../libexec/agent")
	symlink(bin+"/absolute", lib+"/bin/agent")
	symlink(bin+"/sibling", "../../"+filepath.Base(lib)+"/bin/agent")
	symlink(pkg+"/tools", lib+"/bin")
	symlink(bin+"/mixed", "../tools/agent")
	symlink(bin+"/redirect", "../tools/../bin/agent")
	// These chains all end at a regular store file. The lookup must stop
	// at the first step outside the store, including links to directories.
	symlink(base+"/profile", lib)
	symlink(bin+"/host", base+"/profile/bin/agent")
	symlink(bin+"/host-relative", "../../../profile/bin/agent")
	symlink(bin+"/host-dir", base+"/profile/bin")
	symlink(store+"-other/agent", lib+"/bin/agent")
	symlink(bin+"/prefix", store+"-other/agent")
	symlink(bin+"/detour", store+"/../store/"+filepath.Base(lib)+"/bin/agent")
	symlink(bin+"/leave", base+"/profile/bin")
	symlink(bin+"/nested", "leave/../bin/agent")
	symlink(bin+"/internal", store+"/.links/agent")
	symlink(bin+"/loop", "loop")
	symlink(bin+"/broken", "missing")
	symlink(bin+"/trailing", "direct/")
	for _, rel := range []string{"direct", "relative", "absolute", "sibling", "mixed", "redirect"} {
		if err := checkStoreExecutable(store, bin+"/"+rel); err != nil {
			t.Errorf("%s: valid store entry rejected: %v", rel, err)
		}
	}
	for _, rel := range []string{"host", "host-relative", "host-dir/agent", "prefix", "detour", "nested"} {
		entry := bin + "/" + rel
		if final, err := filepath.EvalSymlinks(entry); err != nil || final != lib+"/bin/agent" {
			t.Fatalf("bad test setup for %s: %q %v", rel, final, err)
		}
		if err := checkStoreExecutable(store, entry); err == nil || !strings.Contains(err.Error(), "leaves the Nix store") {
			t.Errorf("%s: expected to reject external hop, got %v", rel, err)
		}
	}
	for _, rel := range []string{"internal", "data", "broken", "direct/..", "trailing", ".", "../libexec"} {
		if err := checkStoreExecutable(store, bin+"/"+rel); err == nil {
			t.Errorf("accepted %s", rel)
		}
	}
	if err := checkStoreExecutable(store, bin+"/loop"); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("loop: %v", err)
	}
}
