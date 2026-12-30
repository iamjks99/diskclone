package sysinfo

import "testing"

func TestIsInternalMeta(t *testing.T) {
	cases := map[string]bool{
		"diskclone.log":                   true,
		"diskclone_report.txt":            true,
		".diskclone_state":                true,
		".diskclone_state/manifest.jsonl": true,
		"sub/bigfile.bin.diskclone.part":  true,
		"normal/file.txt":                 false,
		"sub/diskclone.log":               false,
	}
	for p, want := range cases {
		if got := IsInternalMeta(p); got != want {
			t.Errorf("IsInternalMeta(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestLockFileAcquireRelease(t *testing.T) {
	dst := t.TempDir()
	l1, err := AcquireLock(dst, false)
	if err != nil {
		t.Fatalf("first AcquireLock failed: %v", err)
	}
	if _, err := AcquireLock(dst, false); err == nil {
		t.Fatalf("expected second AcquireLock to fail while lock is held")
	}
	if err := l1.Release(); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	l2, err := AcquireLock(dst, false)
	if err != nil {
		t.Fatalf("AcquireLock after release failed: %v", err)
	}
	_ = l2.Release()
}
