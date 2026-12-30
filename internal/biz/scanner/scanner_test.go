package scanner

import (
	"os"
	"path/filepath"
	"testing"

	"diskclone/internal/biz/model"
)

func TestValidatePathsSafety(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	dst := filepath.Join(tmp, "dst")
	nested := filepath.Join(src, "sub", "backup")

	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, _, err := ValidatePaths(src, src); err == nil {
		t.Fatalf("expected error when src == dst")
	}
	if _, _, err := ValidatePaths(src, nested); err == nil {
		t.Fatalf("expected error when dst is inside src")
	}
	if _, _, err := ValidatePaths(filepath.Join(tmp, "missing"), dst); err == nil {
		t.Fatalf("expected error when src does not exist")
	}
	aSrc, aDst, err := ValidatePaths(src, dst)
	if err != nil || aSrc == "" || aDst == "" {
		t.Fatalf("expected valid paths to succeed, got: err=%v src=%q dst=%q", err, aSrc, aDst)
	}
}

func TestExclusionPolicy(t *testing.T) {
	cfg := model.Config{
		IncludeSystem:   false,
		ExcludePatterns: []string{"*.tmp", "node_modules"},
	}
	if !ShouldExclude(cfg, "$RECYCLE.BIN", "$RECYCLE.BIN") {
		t.Error("expected $RECYCLE.BIN to be excluded by default")
	}
	if !ShouldExclude(cfg, "found.000", "found.000") {
		t.Error("expected found.000 to be excluded by default")
	}
	if ShouldExclude(cfg, "found.txt", "found.txt") {
		t.Error("expected normal file found.txt not to be excluded")
	}
	if !ShouldExclude(cfg, "work/cache.tmp", "cache.tmp") {
		t.Error("expected *.tmp pattern to be excluded")
	}
	if !ShouldExclude(cfg, "app/node_modules", "node_modules") {
		t.Error("expected node_modules pattern to be excluded")
	}
	if ShouldExclude(cfg, "docs/report.pdf", "report.pdf") {
		t.Error("expected normal file not to be excluded")
	}
}
