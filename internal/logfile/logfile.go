// Package logfile is a log file that cannot fill the disk: at its size limit
// it becomes the ".old" file and a new one starts.
package logfile

import (
	"os"
	"path/filepath"
	"sync"
)

const limit = 5 << 20

// File is an open log file.
type File struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

// Open opens or creates a log file that only its owner can read.
func Open(path string) (*File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l := &File{path: path}
	return l, l.open()
}

func (l *File) open() error {
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, info.Size()
	return nil
}

// Write appends one entry.
func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size+int64(len(p)) > limit {
		if err := os.Rename(l.path, l.path+".old"); err == nil {
			l.f.Close()
			if err := l.open(); err != nil {
				return 0, err
			}
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// Close closes the file.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
