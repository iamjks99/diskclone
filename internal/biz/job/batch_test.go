package job_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskclone/internal/biz/job"
	"diskclone/internal/biz/model"
)

func TestBatchConfigUTF8BOMAndOverrides(t *testing.T) {
	// Prefix with UTF-8 BOM (0xEF 0xBB 0xBF) as saved by Windows Notepad.
	raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{
		"defaults": {
			"exclude": ["*.tmp"],
			"retries": 7,
			"skip_verify": false
		},
		"jobs": [
			{ "name": "사진", "src": "/src/a", "dst": "/dst/a", "exclude": ["*.bak"] },
			{ "name": "제외됨", "src": "/src/skip", "dst": "/dst/skip", "enabled": false },
			{ "name": "문서", "src": "/src/b", "dst": "/dst/b", "skip_verify": true }
		]
	}`)...)

	base := model.Config{ContinueOnError: true}
	overrides := model.CLIOverrides{
		Set: map[string]bool{"verify-only": true},
		Cfg: model.Config{VerifyOnly: true},
	}

	jobs, disabled, err := model.ParseBatchConfig(raw, base, overrides)
	if err != nil {
		t.Fatalf("ParseBatchConfig failed on BOM JSON: %v", err)
	}
	if disabled != 1 {
		t.Fatalf("expected 1 disabled job, got %d", disabled)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 enabled jobs, got %d", len(jobs))
	}
	if jobs[0].Label() != "[1/2] 사진" {
		t.Errorf("unexpected label: %s", jobs[0].Label())
	}
	if jobs[0].Config.MaxRetries != 7 {
		t.Errorf("expected inherited retries=7, got %d", jobs[0].Config.MaxRetries)
	}
	if len(jobs[0].Config.ExcludePatterns) != 2 {
		t.Errorf("expected merged excludes [*.tmp, *.bak], got %v", jobs[0].Config.ExcludePatterns)
	}
	if !jobs[0].Config.VerifyOnly || !jobs[1].Config.VerifyOnly {
		t.Errorf("expected CLI --verify-only override to apply to all jobs")
	}
	if !jobs[1].Config.SkipVerify {
		t.Errorf("expected per-job skip_verify=true on job #2")
	}
}

func TestExecuteBatchMultiFolderAndConsolidatedReport(t *testing.T) {
	root := t.TempDir()
	src1 := filepath.Join(root, "src_photos")
	dst1 := filepath.Join(root, "dst_photos")
	src2 := filepath.Join(root, "src_docs")
	dst2 := filepath.Join(root, "dst_docs")

	writeRandomFile(t, filepath.Join(src1, "img1.jpg"), 64*1024)
	writeRandomFile(t, filepath.Join(src1, "ignore.tmp"), 1024)
	writeRandomFile(t, filepath.Join(src2, "report.pdf"), 96*1024)

	enabledTrue := true
	enabledFalse := false
	cfgDoc := model.BatchConfigFile{
		Defaults: &model.JobOptions{
			Exclude: []string{"*.tmp"},
		},
		Jobs: []model.JobSpec{
			{Name: "사진 백업", Src: src1, Dst: dst1, Enabled: &enabledTrue},
			{Name: "비활성 작업", Src: filepath.Join(root, "nonexistent"), Dst: filepath.Join(root, "dst_skip"), Enabled: &enabledFalse},
			{Name: "문서 백업", Src: src2, Dst: dst2, Enabled: &enabledTrue},
		},
	}

	cfgBytes, err := json.MarshalIndent(cfgDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "jobs.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	jobs, disabled, err := job.LoadBatchConfig(cfgPath, model.Config{ContinueOnError: true}, model.CLIOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	batch := job.ExecuteBatch(context.Background(), cfgPath, jobs, disabled, false, job.BatchHooks{})

	if batch.ExitCode != 0 {
		t.Fatalf("expected batch exit code 0, got %d (results=%+v)", batch.ExitCode, batch.Results)
	}
	if batch.SucceededCount != 2 || batch.DisabledCount != 1 {
		t.Fatalf("expected succeeded=2 disabled=1, got succeeded=%d disabled=%d", batch.SucceededCount, batch.DisabledCount)
	}

	// Excluded *.tmp must not have been copied to dst1.
	if _, err := os.Stat(filepath.Join(dst1, "ignore.tmp")); !os.IsNotExist(err) {
		t.Errorf("expected ignore.tmp to be excluded from dst1")
	}

	// Consolidated report must exist next to jobs.json.
	repBytes, err := os.ReadFile(batch.ReportPath)
	if err != nil {
		t.Fatalf("expected consolidated batch report at %s: %v", batch.ReportPath, err)
	}
	if !strings.Contains(string(repBytes), "사진 백업") || !strings.Contains(string(repBytes), "문서 백업") {
		t.Errorf("batch report missing job names:\n%s", string(repBytes))
	}
}

func TestExecuteBatchContinuesAfterSingleJobFailure(t *testing.T) {
	root := t.TempDir()
	srcOK := filepath.Join(root, "src_ok")
	dstOK := filepath.Join(root, "dst_ok")
	writeRandomFile(t, filepath.Join(srcOK, "ok.txt"), 4096)

	cfgPath := filepath.Join(root, "jobs.json")
	raw := []byte(`{
		"jobs": [
			{ "name": "없는 소스", "src": "` + filepath.ToSlash(filepath.Join(root, "missing_src")) + `", "dst": "` + filepath.ToSlash(filepath.Join(root, "dst_fail")) + `" },
			{ "name": "정상 폴더", "src": "` + filepath.ToSlash(srcOK) + `", "dst": "` + filepath.ToSlash(dstOK) + `" }
		]
	}`)
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	jobs, disabled, err := job.LoadBatchConfig(cfgPath, model.Config{ContinueOnError: true}, model.CLIOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	batch := job.ExecuteBatch(context.Background(), cfgPath, jobs, disabled, false, job.BatchHooks{})

	if batch.FailedCount != 1 || batch.SucceededCount != 1 {
		t.Fatalf("expected failed=1 succeeded=1, got failed=%d succeeded=%d", batch.FailedCount, batch.SucceededCount)
	}
	if batch.ExitCode != 1 {
		t.Fatalf("expected consolidated exit code 1, got %d", batch.ExitCode)
	}
}
