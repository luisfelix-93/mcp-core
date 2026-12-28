package logreader

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type LocalLogReader struct{}

const MaxFileSizeBytes = 50 * 1024 * 1024 // 50MB

func NewLocalLogReader() *LocalLogReader {
	return &LocalLogReader{}
}

func (r *LocalLogReader) Read(ctx context.Context, pattern string, opts ReadOptions) (*LogContent, error) {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid path pattern: %v", err)
	}
	if len(matches) == 0 {
		return nil, os.ErrNotExist
	}

	var targetFile string
	var maxTime int64 = -1

	// Resolve wildcard to most recent file
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		if info.IsDir() {
			continue
		}
		if info.ModTime().UnixNano() > maxTime {
			maxTime = info.ModTime().UnixNano()
			targetFile = m
		}
	}

	if targetFile == "" {
		return nil, errors.New("no valid files found matching pattern")
	}

	info, err := os.Stat(targetFile)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxFileSizeBytes {
		return nil, fmt.Errorf("file size %d exceeds maximum allowed %d bytes", info.Size(), MaxFileSizeBytes)
	}

	file, err := os.Open(targetFile)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	if opts.MaxLines <= 0 {
		opts.MaxLines = 1000
	}

	var lines []string
	totalLines := 0

	scanner := bufio.NewScanner(file)
	buf := make([]byte, 4096)
	scanner.Buffer(buf, 4*1024*1024)

	for scanner.Scan() {
		totalLines++
		txt := scanner.Text()

		if opts.FilterLevel != "" && !strings.Contains(strings.ToUpper(txt), strings.ToUpper(opts.FilterLevel)) {
			continue
		}

		if opts.TailMode {
			lines = append(lines, txt)
			if len(lines) > opts.MaxLines {
				lines = lines[1:]
			}
		} else {
			if len(lines) < opts.MaxLines {
				lines = append(lines, txt)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	return &LogContent{
		Lines:         lines,
		TotalLines:    totalLines,
		FileSizeBytes: info.Size(),
		ReadLines:     len(lines),
	}, nil
}
