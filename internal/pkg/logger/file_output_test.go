package logger

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wannanbigpig/gin-layout/config"
	"go.uber.org/zap"
)

const fileTestName = "shared.log"

func TestFileLoggerAllowsOnlyOneProcessAndRecoversAfterKill(t *testing.T) {
	for _, division := range []string{"size", "time"} {
		t.Run(division, func(t *testing.T) {
			base := t.TempDir()
			owner := startLogOwner(t, base, division)
			requireLogContent(t, base, division, "file-owner", true)

			probeFileLogger(t, base, division, "collision", true)
			requireLogContent(t, base, division, "collision", false)

			if err := owner.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := owner.Wait(); err == nil {
				t.Fatal("expected file owner to have been killed")
			}
			lockPath := filepath.Join(base, "logs", fileTestName+"_process_lock")
			if _, err := os.Stat(lockPath); err != nil {
				t.Fatalf("the process lock file should survive a crash: %v", err)
			}
			probeFileLogger(t, base, division, "new-owner", false)
			requireLogContent(t, base, division, "new-owner", true)
		})
	}
}

func TestFileLoggerReloadKeepsLeaseAndClosesRetiredWriter(t *testing.T) {
	base := t.TempDir()
	cfg := *config.GetConfig()
	cfg.BasePath = base
	cfg.Logger.Output = "file"
	cfg.Logger.Filename = fileTestName
	cfg.Logger.DefaultDivision = "size"
	previousCore, previousCloser := rootCore.load(), activeWriterCloser
	t.Cleanup(func() {
		_, last := swapLoggerCore(previousCore, previousCloser)
		closeLoggerWriter(last)
	})
	if err := ReloadLogger(&cfg); err != nil {
		t.Fatal(err)
	}
	oldLogger := Logger.With(zap.String("logger", "old"))
	oldLogFile := activeWriterCloser.(*fileOutput)
	oldLogger.Info("before-prepare")

	// Abort must neither publish the new core nor relinquish the old lease.
	prepared, err := PrepareLoggerReload(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	prepared.Abort()
	if activeWriterCloser != oldLogFile || oldLogFile.writer == nil {
		t.Fatal("aborted reload changed the active file logger")
	}
	probeFileLogger(t, base, "size", "during-abort", true)

	cfg.Logger.DivisionSize.MaxBackups++
	prepared, err = PrepareLoggerReload(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	oldLogger.Info("while-prepared")
	prepared.Commit()
	if activeWriterCloser == oldLogFile || oldLogFile.writer != nil {
		t.Fatal("committing failed to retire the old rotation writer")
	}
	probeFileLogger(t, base, "size", "while-committing", true)
	prepared.Finalize()
	oldLogger.Info("late-old-writer")
	Logger.Info("new-writer")
	if oldLogFile.writer != nil {
		t.Fatal("the retired writer reopened")
	}
	for _, mark := range []string{"before-prepare", "while-prepared", "late-old-writer", "new-writer"} {
		requireLogContent(t, base, "size", mark, true)
	}

	cfg.Logger.Output = "stderr"
	if err := ReloadLogger(&cfg); err != nil {
		t.Fatal(err)
	}
	probeFileLogger(t, base, "size", "after-release", false)
	requireLogContent(t, base, "size", "after-release", true)
}

func startLogOwner(t *testing.T, base, division string) *exec.Cmd {
	t.Helper()
	cmd := logProcess(t, base, division, "file-owner", true)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close() })
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	output, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(output) != "ready" {
		t.Fatalf("log owner did not start: %q (%v)", output, err)
	}
	return cmd
}

func logProcess(t *testing.T, base, division, mark string, hold bool) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFileLoggerProcessHelper$")
	cmd.Env = append(os.Environ(), "GO_LAYOUT_LOG_TEST_BASE="+base, "GO_LAYOUT_LOG_TEST_DIVISION="+division,
		"GO_LAYOUT_LOG_TEST_MARK="+mark, fmt.Sprintf("GO_LAYOUT_LOG_TEST_HOLD=%t", hold))
	return cmd
}

func probeFileLogger(t *testing.T, base, division, mark string, expectFallback bool) {
	t.Helper()
	output, err := logProcess(t, base, division, mark, false).CombinedOutput()
	if err != nil {
		t.Fatalf("log process failed: %v\n%s", err, output)
	}
	warnings := bytes.Count(output, []byte("日志文件已由其他进程使用，改用 stderr"))
	if expectFallback {
		if warnings != 1 || !bytes.Contains(output, []byte(mark)) || bytes.Contains(output, []byte("debug-only")) {
			t.Fatalf("expected one fallback diagnostic and info-level output, got %s", output)
		}
	} else if warnings != 0 || bytes.Contains(output, []byte(mark)) {
		t.Fatalf("expected file output, got %s", output)
	}
}

func requireLogContent(t *testing.T, base, division, mark string, expected bool) {
	t.Helper()
	path := filepath.Join(base, "logs", fileTestName)
	paths := []string{path}
	if division == "time" {
		var err error
		paths, err = filepath.Glob(path + ".????????")
		if err != nil || len(paths) == 0 {
			t.Fatalf("no dated log files at %s: %v", path, err)
		}
	}
	var contents []byte
	for _, name := range paths {
		file, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		contents = append(contents, file...)
	}
	if bytes.Contains(contents, []byte(mark)) != expected {
		t.Fatalf("unexpected log contents for %q: %s", mark, contents)
	}
}

func TestFileLoggerProcessHelper(t *testing.T) {
	base := os.Getenv("GO_LAYOUT_LOG_TEST_BASE")
	if base == "" {
		return
	}
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.BasePath = base
		cfg.Logger.Output = "file"
		cfg.Logger.DefaultDivision = os.Getenv("GO_LAYOUT_LOG_TEST_DIVISION")
		cfg.Logger.Filename = fileTestName
	}))
	if err := InitLogger(); err != nil {
		t.Fatal(err)
	}
	if err := InitLogger(); err != nil {
		t.Fatal(err)
	}
	Logger.Debug("debug-only")
	Logger.Info(os.Getenv("GO_LAYOUT_LOG_TEST_MARK"))
	if os.Getenv("GO_LAYOUT_LOG_TEST_HOLD") == "true" {
		fmt.Println("ready")
		_, _ = os.Stdin.Read(make([]byte, 1))
	}
}
