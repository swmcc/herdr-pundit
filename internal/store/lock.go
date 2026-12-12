package store

import (
	"context"
	"errors"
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

func lock(ctx context.Context, path string, mode lockMode) (*fileLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, filePerm)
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
