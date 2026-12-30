package job_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"diskclone/internal/biz/job"
	"diskclone/internal/biz/model"
	"diskclone/internal/core/sysinfo"
)

func writeRandomFile(t *testing.T, path string, size int) []byte {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, size)
	if size > 0 {
		if _, err := rand.Read(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEndToEndJobCloneAndSHA256Verify(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "target_hdd")

	writeRandomFile(t, filepath.Join(src, "alpha.bin"), 3*1024*1024+123)
	writeRandomFile(t, filepath.Join(src, "nested", "deep", "beta.dat"), 2*1024*1024)
	writeRandomFile(t, filepath.Join(src, "empty.txt"), 0)

	roDir := filepath.Join(src, "readonly_dir")
	writeRandomFile(t, filepath.Join(roDir, "secret.txt"), 4096)
	if runtime.GOOS != "windows" {
		if err := os.Chmod(roDir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(roDir, 0o755)
		if err := os.Symlink("alpha.bin", filepath.Join(src, "link_to_alpha")); err != nil {
			t.Fatal(err)
		}
	}

	sess, err := job.Prepare(model.Config{
		Source:            src,
		Dest:              dst,
		ChunkSize:         512 * 1024,
		SyncIntervalBytes: 1024 * 1024,
		ContinueOnError:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	outcome, err := sess.Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if outcome.ExitCode != 0 || outcome.HasErrors || !outcome.VerifyReport.OK() {
		t.Fatalf("expected clean exit 0 & verify OK, got code=%d issues=%+v", outcome.ExitCode, outcome.VerifyReport.Issues)
	}
	if outcome.VerifyReport.VerifiedFiles != 4 {
		t.Fatalf("expected 4 verified files, got %d", outcome.VerifyReport.VerifiedFiles)
	}
	if _, err := os.Stat(outcome.LogPath); err != nil {
		t.Fatalf("expected target log file to exist: %v", err)
	}
	if _, err := os.Stat(outcome.ReportPath); err != nil {
		t.Fatalf("expected target report file to exist: %v", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(filepath.Join(dst, "readonly_dir"), 0o755)
	}
}

func TestStopStartPauseAndResume(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	writeRandomFile(t, filepath.Join(src, "big1.bin"), 8*1024*1024)
	writeRandomFile(t, filepath.Join(src, "big2.bin"), 8*1024*1024)

	sess, err := job.Prepare(model.Config{
		Source:            src,
		Dest:              dst,
		ChunkSize:         256 * 1024,
		SyncIntervalBytes: 512 * 1024,
		ContinueOnError:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	sess.Ctrl.Stop("테스트 일시정지")
	type res struct {
		out *model.JobOutcome
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := sess.Execute(context.Background())
		done <- res{out, err}
	}()

	time.Sleep(150 * time.Millisecond)
	select {
	case r := <-done:
		t.Fatalf("job should remain paused while stopped, exited early: %+v", r)
	default:
	}

	sess.Ctrl.Start()
	r := <-done
	if r.err != nil || r.out.ExitCode != 0 || !r.out.VerifyReport.OK() {
		t.Fatalf("job failed after Stop->Start: err=%v out=%+v", r.err, r.out)
	}
}

func TestSuddenInterruptionAndByteLevelResume(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	writeRandomFile(t, filepath.Join(src, "01_done.bin"), 1024*1024)
	file2Data := writeRandomFile(t, filepath.Join(src, "02_large.bin"), 10*1024*1024)

	cfg := model.Config{
		Source:            src,
		Dest:              dst,
		ChunkSize:         512 * 1024,
		SyncIntervalBytes: 1024 * 1024,
		ContinueOnError:   true,
	}

	// Run 1: complete initial pass to populate manifest.jsonl, then simulate hard mid-file power cut.
	{
		sess, err := job.Prepare(cfg)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = sess.Execute(context.Background())
		sess.Close()
	}

	_ = os.Remove(filepath.Join(dst, "02_large.bin"))
	partPath := filepath.Join(dst, "02_large.bin"+sysinfo.PartSuffix)
	tornData := make([]byte, 4*1024*1024+12345)
	copy(tornData, file2Data[:4*1024*1024])
	copy(tornData[4*1024*1024:], bytes.Repeat([]byte{0xFF}, 12345))
	if err := os.WriteFile(partPath, tornData, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dst, sysinfo.StateDirName, "inprogress.json"))
	walPath := filepath.Join(dst, sysinfo.StateDirName, "manifest.jsonl")
	if wf, err := os.OpenFile(walPath, os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = wf.WriteString(`{"rel_path":"truncated_power_loss`)
		_ = wf.Close()
	}

	// Run 2: Must skip 01_done.bin, byte-resume 02_large.bin from safe chunk boundary, and verify 100%.
	{
		sess, err := job.Prepare(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer sess.Close()

		outcome, err := sess.Execute(context.Background())
		if err != nil {
			t.Fatalf("Resumed Execute failed: %v", err)
		}
		if outcome.CloneResult.SkippedFiles != 1 {
			t.Fatalf("expected 1 skipped file, got %d", outcome.CloneResult.SkippedFiles)
		}
		if outcome.CloneResult.ResumedFiles != 1 {
			t.Fatalf("expected 1 byte-resumed file, got %d", outcome.CloneResult.ResumedFiles)
		}
		if outcome.ExitCode != 0 || !outcome.VerifyReport.OK() {
			t.Fatalf("expected 100%% verify OK after power-cut resume, got %+v", outcome.VerifyReport.Issues)
		}
	}
}

func TestVerificationDetectsAllDiscrepancies(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	writeRandomFile(t, filepath.Join(src, "ok.bin"), 64*1024)
	writeRandomFile(t, filepath.Join(src, "bitflip.bin"), 64*1024)
	writeRandomFile(t, filepath.Join(src, "missing.bin"), 32*1024)
	writeRandomFile(t, filepath.Join(src, "size_diff.bin"), 32*1024)

	cfg := model.Config{Source: src, Dest: dst, ContinueOnError: true}
	sess1, err := job.Prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess1.Execute(context.Background()); err != nil {
		t.Fatal(err)
	}
	sess1.Close()

	// Inject 4 faults.
	_ = os.Remove(filepath.Join(dst, "missing.bin"))
	_ = os.Truncate(filepath.Join(dst, "size_diff.bin"), 100)
	bfPath := filepath.Join(dst, "bitflip.bin")
	bfData, _ := os.ReadFile(bfPath)
	bfData[len(bfData)/2] ^= 0x01
	_ = os.WriteFile(bfPath, bfData, 0o644)
	_ = os.WriteFile(filepath.Join(dst, "unexpected_extra.txt"), []byte("intruder"), 0o644)

	cfg.VerifyOnly = true
	sess2, err := job.Prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Close()

	out, err := sess2.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 2 || out.VerifyReport.OK() {
		t.Fatalf("expected exit code 2 and verify failure, got code=%d", out.ExitCode)
	}
	r := out.VerifyReport
	if r.MissingCount != 1 || r.SizeMismatchCount != 1 || r.HashMismatchCount != 1 || r.ExtraCount != 1 {
		t.Fatalf("unexpected fault counts: missing=%d size=%d hash=%d extra=%d",
			r.MissingCount, r.SizeMismatchCount, r.HashMismatchCount, r.ExtraCount)
	}
	if !strings.Contains(r.SummaryMessage(), "이상 발견") {
		t.Fatalf("expected Korean warning verdict, got: %s", r.SummaryMessage())
	}
}

func TestSkipsSpecialFIFOWithoutHanging(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX FIFO test")
	}
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	writeRandomFile(t, filepath.Join(src, "normal.txt"), 1024)
	if err := syscall.Mkfifo(filepath.Join(src, "hang_pipe.fifo"), 0o644); err != nil {
		t.Skipf("mkfifo not supported: %v", err)
	}

	sess, err := job.Prepare(model.Config{Source: src, Dest: dst, ContinueOnError: true})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	out, err := sess.Execute(ctx)
	if err != nil {
		t.Fatalf("Execute hung or failed on FIFO: %v", err)
	}
	if out.Plan.SkippedSpecial != 1 || out.ExitCode != 0 {
		t.Fatalf("expected 1 skipped FIFO and exit 0, got skipped=%d code=%d", out.Plan.SkippedSpecial, out.ExitCode)
	}
}

func TestManySmallFilesAndEmptyDirs(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	// Create 500 small files across 50 nested folders + 20 completely empty folders.
	for i := 0; i < 50; i++ {
		dir := filepath.Join(src, "batch", "dir_"+string(rune('a'+i%26))+"_"+string(rune('0'+i/26)))
		for j := 0; j < 10; j++ {
			writeRandomFile(t, filepath.Join(dir, "f_"+string(rune('0'+j))+".txt"), 512)
		}
	}
	for i := 0; i < 20; i++ {
		emptyDir := filepath.Join(src, "empty_tree", "e_"+string(rune('a'+i)))
		if err := os.MkdirAll(emptyDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	sess, err := job.Prepare(model.Config{
		Source:          src,
		Dest:            dst,
		ContinueOnError: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	out, err := sess.Execute(context.Background())
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if out.ExitCode != 0 || !out.VerifyReport.OK() {
		t.Fatalf("expected clean exit 0 & verify OK, got code=%d issues=%+v", out.ExitCode, out.VerifyReport.Issues)
	}
	if out.VerifyReport.VerifiedFiles != 500 {
		t.Fatalf("expected 500 verified files, got %d", out.VerifyReport.VerifiedFiles)
	}
}

func TestScanPlanCacheReuseAndForceRescan(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	writeRandomFile(t, filepath.Join(src, "a.bin"), 64*1024)
	writeRandomFile(t, filepath.Join(src, "b.bin"), 64*1024)

	baseCfg := model.Config{Source: src, Dest: dst, ContinueOnError: true}

	// Run 1: Initial run scans source and saves scan_plan.json.gz.
	{
		sess, err := job.Prepare(baseCfg)
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.Execute(context.Background())
		sess.Close()
		if err != nil || out.ExitCode != 0 {
			t.Fatalf("Run 1 failed: err=%v code=%d", err, out.ExitCode)
		}
		if out.ScanCached {
			t.Fatalf("Run 1 should not use cache")
		}
	}

	// Simulate an interrupted session state (job_state.json != DONE).
	statePath := filepath.Join(dst, sysinfo.StateDirName, "job_state.json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	interrupted := bytes.ReplaceAll(data, []byte(`"DONE"`), []byte(`"INTERRUPTED"`))
	if err := os.WriteFile(statePath, interrupted, 0o644); err != nil {
		t.Fatal(err)
	}

	// Run 2: Resuming an interrupted job MUST automatically reuse scan_plan.json.gz!
	{
		sess, err := job.Prepare(baseCfg)
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.Execute(context.Background())
		sess.Close()
		if err != nil || out.ExitCode != 0 {
			t.Fatalf("Run 2 failed: err=%v code=%d", err, out.ExitCode)
		}
		if !out.ScanCached {
			t.Fatalf("Run 2 expected ScanCached=true on interrupted resume, got false")
		}
	}

	// Add a brand new file to source. Since Run 2 finished with DONE, Run 3 must auto-rescan and copy it!
	writeRandomFile(t, filepath.Join(src, "c_new.bin"), 32*1024)
	{
		sess, err := job.Prepare(baseCfg)
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.Execute(context.Background())
		sess.Close()
		if err != nil || out.ExitCode != 0 {
			t.Fatalf("Run 3 failed: err=%v code=%d", err, out.ExitCode)
		}
		if out.ScanCached {
			t.Fatalf("Run 3 after DONE expected auto-rescan (ScanCached=false), got true")
		}
		if out.VerifyReport.VerifiedFiles != 3 {
			t.Fatalf("Run 3 expected 3 verified files including c_new.bin, got %d", out.VerifyReport.VerifiedFiles)
		}
	}

	// Run 4: Explicit ReuseScan=true reuses cached scan even after DONE.
	{
		cfg := baseCfg
		cfg.ReuseScan = true
		sess, err := job.Prepare(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.Execute(context.Background())
		sess.Close()
		if err != nil || !out.ScanCached {
			t.Fatalf("Run 4 expected ScanCached=true with ReuseScan, got err=%v cached=%v", err, out.ScanCached)
		}
	}

	// Run 5: Explicit Rescan=true forces fresh scan even if interrupted.
	{
		_ = os.WriteFile(statePath, interrupted, 0o644)
		cfg := baseCfg
		cfg.Rescan = true
		sess, err := job.Prepare(cfg)
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.Execute(context.Background())
		sess.Close()
		if err != nil || out.ScanCached {
			t.Fatalf("Run 5 expected ScanCached=false with --rescan, got err=%v cached=%v", err, out.ScanCached)
		}
	}
}
