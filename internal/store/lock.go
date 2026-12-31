package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

type lockMode int

const (
	shared lockMode = unix.LOCK_SH
	// exclusive is for anything that writes.
	exclusive lockMode = unix.LOCK_EX
)

// lockPoll is how often a waiting lock tries again. flock can't take a context,
// so a blocked lock polls rather than sleeping in the kernel where it can't be
// cancelled.
const lockPoll = 10 * time.Millisecond

// fileLock is an flock on a separate lock file. The data files themselves are
// replaced by rename, so locking them would lock an inode nobody reads any more.
type fileLock struct {
	f *os.File
}

// lock takes the lock at path, making its file if need be.
func lock(ctx context.Context, path string, mode lockMode) (*fileLock, error) {
	return lockFile(ctx, path, mode, os.O_CREATE)
}

// lockExisting is lock for a file that may have been deleted along with what it
// guards. It never makes one, and gives fs.ErrNotExist if it's gone.
func lockExisting(ctx context.Context, path string, mode lockMode) (*fileLock, error) {
	return lockFile(ctx, path, mode, 0)
}

func lockFile(ctx context.Context, path string, mode lockMode, create int) (*fileLock, error) {
	for {
		l, err := lockOnce(ctx, path, mode, create)
		if err != nil {
			return nil, err
		}
		// The file may have been deleted while we waited for it. Then our lock is
		// on a file nobody else can open, so it guards nothing. Try again.
		held, err := l.f.Stat()
		if err != nil {
			l.unlock()
			return nil, err
		}
		if now, err := os.Stat(path); err == nil && os.SameFile(held, now) {
			return l, nil
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			l.unlock()
			return nil, err
		}
		l.unlock()
	}
}

func lockOnce(ctx context.Context, path string, mode lockMode, create int) (*fileLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|create, filePerm)
	if err != nil {
		return nil, err
	}
	for {
		err := unix.Flock(int(f.Fd()), int(mode)|unix.LOCK_NB)
		if err == nil {
			return &fileLock{f: f}, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

func (l *fileLock) unlock() {
	_ = unix.Flock(int(l.f.Fd()), unix.LOCK_UN)
	_ = l.f.Close()
}
