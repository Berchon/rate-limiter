package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Berchon/rate-limiter/internal/infra/config"
	"github.com/go-chi/chi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeServer struct {
	startFn func() error
	stopFn  func(ctx context.Context) error
	addr    string
}

func (f *fakeServer) Start() error {
	if f.startFn != nil {
		return f.startFn()
	}
	return nil
}

func (f *fakeServer) Stop(ctx context.Context) error {
	if f.stopFn != nil {
		return f.stopFn(ctx)
	}
	return nil
}

func (f *fakeServer) Addr() string {
	return f.addr
}

func (f *fakeServer) Router() *chi.Mux {
	return nil
}

type fakeCloser struct {
	closeCount atomic.Int32
	err        error
}

func (f *fakeCloser) Close() error {
	f.closeCount.Add(1)
	return f.err
}

func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewApp(t *testing.T) {
	t.Run("initializes successfully with memory storage", func(t *testing.T) {
		t.Setenv("PORT", "18080")
		t.Setenv("STORAGE_TYPE", config.StorageTypeMemory)

		application, err := NewApp()
		require.NoError(t, err)
		require.NotNil(t, application)

		require.NoError(t, application.Stop(context.Background()))
	})

	t.Run("returns error when configuration is invalid", func(t *testing.T) {
		t.Setenv("PORT", "invalid-port")

		application, err := NewAppWithLogger(newDiscardLogger())
		require.Error(t, err)
		assert.Nil(t, application)
		assert.Contains(t, err.Error(), "loading configuration")
	})

	t.Run("returns error when dependency wiring fails", func(t *testing.T) {
		t.Setenv("PORT", "18080")
		t.Setenv("STORAGE_TYPE", config.StorageTypeRedis)
		t.Setenv("REDIS_URL", "redis://localhost:6379/notanumber")

		application, err := NewAppWithLogger(newDiscardLogger())
		require.Error(t, err)
		assert.Nil(t, application)
		assert.Contains(t, err.Error(), "building dependencies")
	})

	t.Run("accepts nil logger and falls back to default", func(t *testing.T) {
		t.Setenv("PORT", "18080")
		t.Setenv("STORAGE_TYPE", config.StorageTypeMemory)

		application, err := NewAppWithLogger(nil)
		require.NoError(t, err)
		require.NotNil(t, application)
	})
}

func TestApp_Run(t *testing.T) {
	t.Run("gracefully shuts down server and closes dependencies on context cancellation", func(t *testing.T) {
		startedCh := make(chan struct{})
		stopCh := make(chan struct{})
		var stopOnce sync.Once

		srv := &fakeServer{
			startFn: func() error {
				close(startedCh)
				<-stopCh
				return nil
			},
			stopFn: func(context.Context) error {
				stopOnce.Do(func() { close(stopCh) })
				return nil
			},
		}
		closer := &fakeCloser{}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		<-startedCh
		cancel()

		require.NoError(t, <-errCh)
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("returns error and closes resources when server fails to start", func(t *testing.T) {
		startErr := errors.New("address already in use")
		srv := &fakeServer{
			startFn: func() error {
				return startErr
			},
		}
		closer := &fakeCloser{}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

		err := application.Run(context.Background())

		require.ErrorIs(t, err, startErr)
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("closes resources when server exits cleanly before context cancellation", func(t *testing.T) {
		srv := &fakeServer{
			startFn: func() error { return nil },
		}
		closer := &fakeCloser{}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, nil)

		require.NoError(t, application.Run(context.Background()))
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("joins stop and closer errors during shutdown", func(t *testing.T) {
		startedCh := make(chan struct{})
		stopCh := make(chan struct{})
		stopErr := errors.New("shutdown deadline exceeded")
		closeErr := errors.New("redis close failed")

		srv := &fakeServer{
			startFn: func() error {
				close(startedCh)
				<-stopCh
				return nil
			},
			stopFn: func(context.Context) error {
				close(stopCh)
				return stopErr
			},
		}
		closer := &fakeCloser{err: closeErr}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		<-startedCh
		cancel()

		err := <-errCh
		require.ErrorIs(t, err, stopErr)
		require.ErrorIs(t, err, closeErr)
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("joins server exit error with stop and closer errors and logs error outcome", func(t *testing.T) {
		startedCh := make(chan struct{})
		stopCh := make(chan struct{})
		serverErr := errors.New("serve failed")
		stopErr := errors.New("stop failed")
		closeErr := errors.New("close failed")

		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))

		srv := &fakeServer{
			startFn: func() error {
				close(startedCh)
				<-stopCh
				return serverErr
			},
			stopFn: func(ctx context.Context) error {
				_, hasDeadline := ctx.Deadline()
				assert.True(t, hasDeadline, "shutdown context must have a deadline")
				close(stopCh)
				return stopErr
			},
		}
		closer := &fakeCloser{err: closeErr}
		application := NewAppWithComponents(nil, srv, closer, logger)

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		<-startedCh
		cancel()

		err := <-errCh
		require.ErrorIs(t, err, serverErr)
		require.ErrorIs(t, err, stopErr)
		require.ErrorIs(t, err, closeErr)
		assert.Contains(t, logBuf.String(), "application shutdown completed with errors")
	})

	t.Run("does not deadlock when server ignores Stop and exceeds shutdownTimeout", func(t *testing.T) {
		startedCh := make(chan struct{})
		releaseStart := make(chan struct{})
		t.Cleanup(func() { close(releaseStart) })

		srv := &fakeServer{
			startFn: func() error {
				close(startedCh)
				<-releaseStart
				return nil
			},
			stopFn: func(ctx context.Context) error {
				<-ctx.Done()
				return ctx.Err()
			},
		}
		closer := &fakeCloser{}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger()).(*app)
		application.shutdownTimeout = 30 * time.Millisecond

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		<-startedCh
		cancel()

		select {
		case err := <-errCh:
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.ErrorContains(t, err, "waiting for http server exit")
		case <-time.After(2 * time.Second):
			t.Fatal("Run deadlocked when server did not exit before shutdownTimeout")
		}
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("prefers already-buffered server exit error over shutdownCtx timeout", func(t *testing.T) {
		startedCh := make(chan struct{})
		stopEnteredCh := make(chan struct{})
		startReturningCh := make(chan struct{})
		serveErr := errors.New("real serve error")

		srv := &fakeServer{
			startFn: func() error {
				close(startedCh)
				<-stopEnteredCh
				close(startReturningCh)
				return serveErr
			},
			stopFn: func(ctx context.Context) error {
				close(stopEnteredCh)
				<-startReturningCh
				<-ctx.Done()
				return ctx.Err()
			},
		}
		closer := &fakeCloser{}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger()).(*app)
		application.shutdownTimeout = 50 * time.Millisecond

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- application.Run(ctx)
		}()

		<-startedCh
		cancel()

		select {
		case err := <-errCh:
			require.ErrorIs(t, err, serveErr)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			assert.NotContains(t, err.Error(), "waiting for http server exit")
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not return after shutdown")
		}
	})

	t.Run("joins early server exit error with closer error", func(t *testing.T) {
		startErr := errors.New("bind failure")
		closeErr := errors.New("redis close error")

		srv := &fakeServer{startFn: func() error { return startErr }}
		closer := &fakeCloser{err: closeErr}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

		err := application.Run(context.Background())
		require.ErrorIs(t, err, startErr)
		require.ErrorIs(t, err, closeErr)
	})

	t.Run("returns closer error when server exits cleanly before cancellation", func(t *testing.T) {
		closeErr := errors.New("cleanup error")
		srv := &fakeServer{startFn: func() error { return nil }}
		closer := &fakeCloser{err: closeErr}
		application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

		err := application.Run(context.Background())
		require.ErrorIs(t, err, closeErr)
	})
}

func TestApp_Start_GracefulShutdownOnSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			startedCh := make(chan struct{})
			stopCh := make(chan struct{})
			var stopOnce sync.Once

			srv := &fakeServer{
				startFn: func() error {
					close(startedCh)
					<-stopCh
					return nil
				},
				stopFn: func(context.Context) error {
					stopOnce.Do(func() { close(stopCh) })
					return nil
				},
			}
			closer := &fakeCloser{}
			application := NewAppWithComponents(&config.Config{Port: "8080"}, srv, closer, newDiscardLogger())

			errCh := make(chan error, 1)
			go func() {
				errCh <- application.Start()
			}()

			<-startedCh
			require.NoError(t, syscall.Kill(syscall.Getpid(), sig))

			select {
			case err := <-errCh:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Fatalf("application did not shut down after %s", sig)
			}

			assert.Equal(t, int32(1), closer.closeCount.Load())
		})
	}
}

func TestApp_Stop_IdempotentClose(t *testing.T) {
	t.Run("closes resources once on repeated calls without error", func(t *testing.T) {
		srv := &fakeServer{}
		closer := &fakeCloser{}
		application := NewAppWithComponents(nil, srv, closer, newDiscardLogger())

		require.NoError(t, application.Stop(context.Background()))
		require.NoError(t, application.Stop(context.Background()))
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("caches wrapped closer error across repeated Stop calls", func(t *testing.T) {
		closeErr := errors.New("connection close failed")
		srv := &fakeServer{}
		closer := &fakeCloser{err: closeErr}
		application := NewAppWithComponents(nil, srv, closer, newDiscardLogger())

		err1 := application.Stop(context.Background())
		err2 := application.Stop(context.Background())

		require.ErrorIs(t, err1, closeErr)
		assert.ErrorContains(t, err1, "closing application dependencies")
		require.ErrorIs(t, err2, closeErr)
		assert.ErrorContains(t, err2, "closing application dependencies")
		assert.Equal(t, int32(1), closer.closeCount.Load())
	})

	t.Run("handles nil closer and propagates server stop error", func(t *testing.T) {
		stopErr := errors.New("server stop failed")
		srv := &fakeServer{stopFn: func(context.Context) error { return stopErr }}
		application := NewAppWithComponents(nil, srv, nil, newDiscardLogger())

		err := application.Stop(context.Background())
		require.ErrorIs(t, err, stopErr)
	})
}
