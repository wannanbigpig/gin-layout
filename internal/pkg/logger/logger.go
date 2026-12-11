package logger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	rotatelogs "github.com/lestrrat-go/file-rotatelogs"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/wannanbigpig/gin-layout/config"
)

// swappableCore 是一个可在运行时原子替换底层 zapcore.Core 的包装。
// 借助它，全局 Logger 只需构建一次且永不重新赋值，热重载/测试替换只切换内部 core，
// 从而消除对导出变量 Logger 的并发读写竞争，同时保留 reload 对所有调用点生效。
type swappableCore struct {
	inner atomic.Pointer[zapcore.Core] // 配置重载时可原子替换的日志核心
}

// load 原子读取当前日志核心，尚未设置时返回空日志核心。
func (s *swappableCore) load() zapcore.Core {
	if c := s.inner.Load(); c != nil {
		return *c
	}
	return zapcore.NewNopCore()
}

// store 原子替换底层使用的日志核心。
func (s *swappableCore) store(core zapcore.Core) {
	if core == nil {
		core = zapcore.NewNopCore()
	}
	s.inner.Store(&core)
}

// Enabled 判断当前日志核心是否接受指定级别的消息。
func (s *swappableCore) Enabled(level zapcore.Level) bool { return s.load().Enabled(level) }

// With 返回附带指定结构化字段的日志核心。
func (s *swappableCore) With(fields []zapcore.Field) zapcore.Core { return s.load().With(fields) }

// Check 按当前日志级别将可写入的条目关联到可切换日志核心。
func (s *swappableCore) Check(entry zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if s.load().Enabled(entry.Level) {
		return ce.AddCore(entry, s)
	}
	return ce
}

// Write 使用当前日志核心写入日志条目及字段。
func (s *swappableCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	return s.load().Write(entry, fields)
}

// Sync 将当前日志核心的缓冲内容刷到输出端。
func (s *swappableCore) Sync() error { return s.load().Sync() }

var (
	// rootCore 将全局日志转发给当前生效的 zap 核心，热重载时可原子切换。
	rootCore = &swappableCore{}
	// Logger 仅构建一次，底层 core 通过 rootCore 原子替换；调用点可安全并发读取。
	Logger = zap.New(rootCore, zap.AddCaller())

	// loggerOnce 保证 InitLogger 只按启动配置初始化一次。
	loggerOnce sync.Once
	// loggerMu 串行切换日志核心及对应输出端，防止并发替换时二者错配。
	loggerMu sync.Mutex
	// initErr 保存首次初始化日志输出的错误，供后续 InitLogger 调用返回。
	initErr error

	// activeWriterCloser 记录当前日志输出端的关闭句柄，切换输出时用于回收旧资源。
	activeWriterCloser io.Closer
)

// InitLogger 初始化全局日志实例。
func InitLogger() error {
	loggerOnce.Do(func() {
		bundle, err := buildCoreBundle(config.GetConfig())
		if err != nil {
			initErr = fmt.Errorf("创建zap日志包失败: %w", err)
			return
		}
		swapLoggerCore(bundle.core, bundle.closer)
		bundle.reportFileFallback()
	})
	return initErr
}

// ReloadLogger 根据新配置重建底层日志 core。
func ReloadLogger(cfg *config.Conf) error {
	bundle, err := buildCoreBundle(cfg)
	if err != nil {
		return err
	}
	reloadLoggerCore(bundle.core, bundle.closer)
	bundle.reportFileFallback()
	return nil
}

// PrepareLoggerReload 构建候选日志输出，但不提前替换或关闭当前输出。
func PrepareLoggerReload(cfg *config.Conf) (config.ConfigReloadChange, error) {
	bundle, err := buildCoreBundle(cfg)
	if err != nil {
		return config.ConfigReloadChange{}, err
	}
	var oldCore zapcore.Core
	var oldCloser io.Closer
	return config.ConfigReloadChange{
		Commit: func() { oldCore, oldCloser = swapLoggerCore(bundle.core, bundle.closer) },
		Abort:  func() { _ = bundle.core.Sync(); closeLoggerWriter(bundle.closer) },
		Finalize: func() {
			if oldCore != nil {
				_ = oldCore.Sync()
			}
			closeLoggerWriter(oldCloser)
			bundle.reportFileFallback()
		},
	}, nil
}

// current 返回当前全局 zap 日志实例。
func current() *zap.Logger {
	return Logger
}

// ReplaceLoggerForTesting 临时替换全局 logger 的底层 core，并返回恢复函数。
func ReplaceLoggerForTesting(logger *zap.Logger) func() {
	loggerMu.Lock()
	previous := rootCore.load()
	if logger != nil {
		rootCore.store(logger.Core())
	} else {
		rootCore.store(zapcore.NewNopCore())
	}
	loggerMu.Unlock()

	return func() {
		loggerMu.Lock()
		rootCore.store(previous)
		loggerMu.Unlock()
	}
}

// Info 使用当前全局 logger 记录 info 日志。
func Info(msg string, fields ...zap.Field) {
	current().Info(msg, fields...)
}

// Error 使用当前全局 logger 记录 error 日志。
func Error(msg string, fields ...zap.Field) {
	current().Error(msg, fields...)
}

// Warn 使用当前全局 logger 记录 warn 日志。
func Warn(msg string, fields ...zap.Field) {
	current().Warn(msg, fields...)
}

// coreBundle 将日志核心与关闭其输出目标所需的资源放在一起。
type coreBundle struct {
	core         zapcore.Core // 本次配置创建的日志核心
	closer       io.Closer    // 释放替换下来的日志输出端
	fallbackPath string       // 文件锁不可用时记录原配置路径，空表示使用配置的输出
	fallbackErr  error        // 文件锁打开或获取失败的原因，空表示被其他进程持有
}

// reloadLoggerCore 切换日志核心后刷新旧核心并关闭旧输出端。
func reloadLoggerCore(core zapcore.Core, closer io.Closer) {
	oldCore, oldCloser := swapLoggerCore(core, closer)
	_ = oldCore.Sync()
	closeLoggerWriter(oldCloser)
}

// swapLoggerCore 在锁内切换日志核心和输出端，返回待释放的旧资源。
func swapLoggerCore(core zapcore.Core, closer io.Closer) (zapcore.Core, io.Closer) {
	loggerMu.Lock()
	defer loggerMu.Unlock()

	oldCore := rootCore.load()
	oldCloser := activeWriterCloser
	if output, ok := closer.(*fileOutput); ok {
		output.activate()
	}
	rootCore.store(core)
	activeWriterCloser = closer
	return oldCore, oldCloser
}

// closeLoggerWriter 关闭非空的日志输出端。
func closeLoggerWriter(closer io.Closer) {
	if closer == nil {
		return
	}
	_ = closer.Close()
}

// reportFileFallback 在发布完成后报告文件输出降级，放弃的候选不产生诊断。
func (b coreBundle) reportFileFallback() {
	if b.fallbackPath == "" {
		return
	}
	logger := zap.New(b.core)
	if b.fallbackErr == nil {
		logger.Warn("日志文件已由其他进程使用，改用 stderr", zap.String("file", b.fallbackPath))
		return
	}
	logger.Warn("无法独占日志文件，改用 stderr", zap.String("file", b.fallbackPath), zap.Error(b.fallbackErr))
}

// buildCoreBundle 根据配置准备日志核心和输出，等待发布后才开始文件写入。
func buildCoreBundle(cfg *config.Conf) (coreBundle, error) {
	if cfg == nil {
		cfg = config.GetConfig()
	}

	if cfg.Logger.Output == "stderr" {
		l, err := zap.NewDevelopment()
		if err != nil {
			return coreBundle{}, err
		}
		return coreBundle{core: l.Core()}, nil
	}

	encoderConfig := zap.NewProductionEncoderConfig()
	encoderConfig.EncodeTime = func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
		enc.AppendString(t.Format("2006-01-02 15:04:05.000"))
	}
	encoderConfig.EncodeLevel = zapcore.CapitalLevelEncoder
	encoder := zapcore.NewConsoleEncoder(encoderConfig)
	filename := filepath.Join(cfg.BasePath, "logs", cfg.Logger.Filename)
	path, lease, err := acquireFileLease(filename)
	if lease == nil {
		writer := zapcore.Lock(zapcore.AddSync(os.Stderr))
		return coreBundle{
			core:         zapcore.NewCore(encoder, writer, zap.InfoLevel),
			fallbackPath: filename,
			fallbackErr:  err,
		}, nil
	}

	var writer io.WriteCloser
	if cfg.Logger.DefaultDivision == "size" {
		writer = getLumberJackWriter(cfg, path)
	} else {
		writer, err = getRotateWriter(cfg, path)
		if err != nil {
			_ = lease.release()
			return coreBundle{}, err
		}
	}

	output := &fileOutput{lease: lease, writer: writer}
	return coreBundle{core: zapcore.NewCore(encoder, zapcore.AddSync(output), zap.InfoLevel), closer: output}, nil
}

// getRotateWriter 按日期切割日志
func getRotateWriter(cfg *config.Conf, filename string) (io.WriteCloser, error) {
	maxAge := time.Duration(cfg.Logger.DivisionTime.MaxAge)
	rotationTime := time.Duration(cfg.Logger.DivisionTime.RotationTime)
	hook, err := rotatelogs.New(
		filename+".%Y%m%d",
		rotatelogs.WithLinkName(filename),
		rotatelogs.WithMaxAge(time.Hour*24*maxAge),
		rotatelogs.WithRotationTime(time.Hour*rotationTime),
	)
	if err != nil {
		return nil, err
	}
	return hook, nil
}

// getLumberJackWriter 按文件切割日志
func getLumberJackWriter(cfg *config.Conf, filename string) *lumberjack.Logger {
	return &lumberjack.Logger{
		Filename:   filename,
		MaxSize:    cfg.Logger.DivisionSize.MaxSize,
		MaxBackups: cfg.Logger.DivisionSize.MaxBackups,
		MaxAge:     cfg.Logger.DivisionSize.MaxAge,
		Compress:   cfg.Logger.DivisionSize.Compress,
	}
}
