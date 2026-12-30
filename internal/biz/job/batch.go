package job

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"diskclone/internal/biz/model"
	"diskclone/internal/core/ioops"
	"diskclone/internal/core/sysinfo"
)

const BatchReportFileName = "diskclone_batch_report.txt"

// BatchHooks lets presentation adapters (such as TUI/CLI) observe each job session
// without leaking UI dependencies into the Business layer.
type BatchHooks struct {
	OnSessionStart func(rj model.ResolvedJob, sess *Session) (cleanup func())
}

// LoadBatchConfig reads a JSON config file from disk and resolves all enabled jobs.
func LoadBatchConfig(configPath string, base model.Config, overrides model.CLIOverrides) ([]model.ResolvedJob, int, error) {
	raw, err := os.ReadFile(sysinfo.LongPath(configPath))
	if err != nil {
		return nil, 0, fmt.Errorf("JSON 설정 파일 읽기 실패 (%s): %w", configPath, err)
	}
	return model.ParseBatchConfig(raw, base, overrides)
}

// WriteSampleConfig writes a sample jobs.json template to targetPath.
func WriteSampleConfig(targetPath string) error {
	if dir := filepath.Dir(targetPath); dir != "" && dir != "." {
		if err := os.MkdirAll(sysinfo.LongPath(dir), 0o755); err != nil {
			return err
		}
	}
	return ioops.AtomicWriteBytes(targetPath, []byte(model.SampleBatchConfigJSON()))
}

// ExecuteBatch runs all resolved jobs sequentially (preventing HDD head thrashing),
// aggregates outcomes, and saves a consolidated report next to configPath.
func ExecuteBatch(
	ctx context.Context,
	configPath string,
	jobs []model.ResolvedJob,
	disabledCount int,
	stopOnError bool,
	hooks BatchHooks,
) *model.BatchOutcome {
	batchStart := time.Now()
	batch := &model.BatchOutcome{
		ConfigPath:    configPath,
		StartedAt:     batchStart,
		DisabledCount: disabledCount,
		Results:       make([]model.BatchJobResult, 0, len(jobs)),
	}

	aborted := false

	for _, rj := range jobs {
		if aborted || ctx.Err() != nil {
			batch.SkippedCount++
			batch.Results = append(batch.Results, model.BatchJobResult{
				Index:    rj.Index,
				Name:     rj.Name,
				Source:   rj.Config.Source,
				Dest:     rj.Config.Dest,
				Status:   "미실행(중단됨)",
				ExitCode: 130,
			})
			continue
		}

		jobStart := time.Now()
		sess, err := Prepare(rj.Config)
		if err != nil {
			batch.FailedCount++
			batch.Results = append(batch.Results, model.BatchJobResult{
				Index:    rj.Index,
				Name:     rj.Name,
				Source:   rj.Config.Source,
				Dest:     rj.Config.Dest,
				Status:   "초기화 실패",
				ExitCode: 1,
				Elapsed:  time.Since(jobStart),
				ErrMsg:   err.Error(),
			})
			if stopOnError {
				aborted = true
			}
			continue
		}

		sess.Stats.SetJobLabel(rj.Label())
		sess.Log.State("배치 작업 시작: %s (%s -> %s)", rj.Label(), sess.Cfg.Source, sess.Cfg.Dest)

		var cleanup func()
		if hooks.OnSessionStart != nil {
			cleanup = hooks.OnSessionStart(rj, sess)
		}

		out, execErr := sess.Execute(ctx)
		if cleanup != nil {
			cleanup()
		}
		sess.Close()

		elapsed := time.Since(jobStart)
		res := model.BatchJobResult{
			Index:    rj.Index,
			Name:     rj.Name,
			Source:   sess.Cfg.Source,
			Dest:     sess.Cfg.Dest,
			Elapsed:  elapsed,
			Outcome:  out,
			ExitCode: out.ExitCode,
		}

		switch {
		case out.Cancelled || errors.Is(execErr, context.Canceled):
			res.Status = "안전 중단됨"
			res.ExitCode = 130
			batch.Cancelled = true
			aborted = true
		case execErr != nil:
			res.Status = "실행 오류"
			res.ErrMsg = execErr.Error()
			batch.FailedCount++
			if stopOnError {
				aborted = true
			}
		case out.HasErrors:
			res.Status = "검증/복제 이상"
			batch.WarnCount++
			if stopOnError {
				aborted = true
			}
		default:
			res.Status = "정상 완료"
			batch.SucceededCount++
		}

		batch.Results = append(batch.Results, res)
	}

	batch.Elapsed = time.Since(batchStart)

	// Determine consolidated exit code.
	switch {
	case batch.Cancelled:
		batch.ExitCode = 130
	case batch.WarnCount > 0:
		batch.ExitCode = 2
	case batch.FailedCount > 0:
		batch.ExitCode = 1
	default:
		batch.ExitCode = 0
	}

	// Save consolidated batch report next to configPath.
	if configPath != "" {
		reportDir := filepath.Dir(configPath)
		if reportDir == "" {
			reportDir = "."
		}
		reportPath := filepath.Join(reportDir, BatchReportFileName)
		if err := ioops.AtomicWriteBytes(reportPath, []byte(batch.FormatSummaryReport())); err == nil {
			if abs, aerr := filepath.Abs(reportPath); aerr == nil {
				batch.ReportPath = abs
			} else {
				batch.ReportPath = reportPath
			}
		}
	}

	return batch
}
